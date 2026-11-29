package Responsibility

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/anyscapelabs/argus/Services/Chat"
	"github.com/anyscapelabs/argus/Services/Shared"
	"github.com/anyscapelabs/argus/Storage"
)

var errReconnect = errors.New("reconnect the agent's Gmail account")

func fingerprint(kind, payload string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + payload))
	return hex.EncodeToString(sum[:])
}
func address(s string) bool {
	a, err := mail.ParseAddress(s)
	return err == nil && a.Address == s && !strings.ContainsAny(s, "\r\n,;")
}
func prepareApproval(q Storage.RowsDB, r Storage.Responsibility, run, raw string, now time.Time) (Storage.Approval, error) {
	var a Storage.Approval
	var in struct {
		Kind    string             `json:"action_kind"`
		Payload Chat.ApprovalEmail `json:"payload"`
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if !json.Valid([]byte(raw)) || dec.Decode(&in) != nil || in.Kind != "email_send" {
		return a, errors.New("only an exact email_send payload is supported")
	}
	p := in.Payload
	if len(p.To) == 0 || len(p.To)+len(p.CC) > MaxBatchItemsPerApproval || !validText(p.Subject, 1, 200) || strings.ContainsAny(p.Subject, "\r\n") || !validText(p.Body, 1, 20000) {
		return a, errors.New("email requires recipients (max 25), subject and body")
	}
	for _, v := range append(append([]string{}, p.To...), p.CC...) {
		if !address(v) {
			return a, errors.New("recipient must be one email address")
		}
	}
	ids, err := Storage.RespIDs(q, `SELECT m.id FROM agent_connections b JOIN mcp_connections m ON m.id=b.connection_id WHERE b.agent_id=? AND m.server_id='gmail' AND m.status='connected' AND (?='' OR m.id=?)`, r.AgentID, p.ConnectionID, p.ConnectionID)
	if err != nil {
		return a, err
	}
	if len(ids) == 0 {
		return a, errReconnect
	}
	if len(ids) != 1 {
		return a, errors.New("choose one Gmail connection_id")
	}
	p.ConnectionID = ids[0]
	if err = q.QueryRow(`SELECT account_email FROM mcp_connections WHERE id=?`, p.ConnectionID).Scan(&p.From); err != nil {
		return a, err
	}
	if !address(p.From) {
		return a, errReconnect
	}
	body := jsonText(p)
	return Storage.Approval{ID: id("ap_"), ResponsibilityID: r.ID, RunID: run, ActionKind: in.Kind, PayloadJSON: body, PayloadHash: fingerprint(in.Kind, body), Summary: fmt.Sprintf("send one email to %d recipient(s)", len(p.To)+len(p.CC)), Status: Storage.ApprovalPending, ExpiresAt: now.AddDate(0, 0, ApprovalExpiryDays).UnixMilli()}, nil
}
func saveApproval(c *change, a Storage.Approval) error {
	_, err := c.tx.Exec(`INSERT INTO responsibility_approvals(id,responsibility_id,run_id,action_kind,payload_json,payload_hash,summary,status,expires_at) VALUES(?,?,?,?,?,?,?,?,?)`, a.ID, a.ResponsibilityID, a.RunID, a.ActionKind, a.PayloadJSON, a.PayloadHash, a.Summary, a.Status, a.ExpiresAt)
	if err != nil {
		return err
	}
	c.approval = a.ID
	return c.move(Storage.RespWaitingApproval, "approval")
}

func (s *Service) Approve(aid string) error { return s.resolve(aid, true) }
func (s *Service) Deny(aid string) error    { return s.resolve(aid, false) }
func (s *Service) resolve(aid string, approve bool) error {
	done, err := s.enter()
	if err != nil {
		return err
	}
	defer done()
	a, err := Storage.ReadApproval(s.db().SQL(), aid)
	if err != nil {
		return err
	}
	var p Chat.ApprovalEmail
	var action Storage.Action
	var rejected error
	var agent string
	err = s.change(a.ResponsibilityID, func(c *change) error {
		a, err = Storage.ReadApproval(c.tx, aid)
		if err != nil {
			return err
		}
		agent = c.r.AgentID
		if a.Status != Storage.ApprovalPending || c.from != Storage.RespWaitingApproval {
			return errors.New("approval is no longer pending")
		}
		if c.r.DeadlineAt != nil && *c.r.DeadlineAt <= c.now {
			rejected = errors.New("goal deadline passed")
			return c.move(Storage.RespCancelled, "deadline")
		}
		if a.ExpiresAt <= c.now {
			rejected = errors.New("approval expired")
			return closeApproval(c, a, Storage.ApprovalExpired, "approval_expired")
		}
		if !approve {
			return closeApproval(c, a, Storage.ApprovalDenied, "")
		}
		if a.ActionKind != "email_send" || fingerprint(a.ActionKind, a.PayloadJSON) != a.PayloadHash || json.Unmarshal([]byte(a.PayloadJSON), &p) != nil {
			rejected = errors.New("payload changed; a new approval is required")
			return closeApproval(c, a, Storage.ApprovalRevoked, "payload_changed")
		}
		if s.sendEmail == nil {
			return errors.New("email is unavailable")
		}
		// A persisted action and the single-use resolution precede any
		// provider I/O. Recovery only consults the ledger; it never resends.
		action = Storage.Action{ID: id("act_"), AgentID: agent, Kind: a.ActionKind, ConnectionID: p.ConnectionID, Provider: "gmail", OpID: "op_" + aid, RequestJSON: a.PayloadJSON, Status: "requested", CreatedAt: c.now, UpdatedAt: c.now}
		if err = Storage.CreateAction(c.tx, action); err != nil {
			return err
		}
		_, err = c.tx.Exec(`UPDATE responsibility_approvals SET status='approved',action_id=?,resolved_at=? WHERE id=? AND status='pending'`, action.ID, c.now, aid)
		return err
	})
	if err != nil {
		return err
	}
	if rejected != nil {
		return rejected
	}
	if approve {
		ctx, cancel := context.WithTimeout(s.ctx, RunTimeoutSeconds*time.Second)
		defer cancel()
		// The executor records Gmail's verdict before returning. Settle from
		// that ledger, just as recovery does: an error may be a known refusal.
		_ = s.sendEmail(ctx, action, p)
		if err = s.settleSend(aid); err != nil {
			return err
		}
	}
	s.core.EmitEvent(Shared.EventApprovalResolved, map[string]string{"id": aid, "approval_id": aid, "agent_id": agent, "responsibility_id": a.ResponsibilityID, "status": map[bool]string{true: "approved", false: "denied"}[approve]})
	return nil
}
func closeApproval(c *change, a Storage.Approval, status, reason string) error {
	if err := settleCard(c, a.ID, status); err != nil {
		return err
	}
	if _, err := c.tx.Exec(`UPDATE responsibility_approvals SET status=?,resolved_at=? WHERE id=? AND status='pending'`, status, c.now, a.ID); err != nil {
		return err
	}
	if status == Storage.ApprovalDenied {
		return c.move(Storage.RespActive, "")
	}
	return c.move(Storage.RespBlocked, reason)
}
func (s *Service) expire(aid string) error {
	a, err := Storage.ReadApproval(s.db().SQL(), aid)
	if err != nil {
		return err
	}
	return s.change(a.ResponsibilityID, func(c *change) error {
		a, err := Storage.ReadApproval(c.tx, aid)
		if err != nil {
			return err
		}
		if a.Status != Storage.ApprovalPending || c.from != Storage.RespWaitingApproval {
			return errSkip
		}
		return closeApproval(c, a, Storage.ApprovalExpired, "approval_expired")
	})
}
func (s *Service) settleSend(aid string) error {
	a, err := Storage.ReadApproval(s.db().SQL(), aid)
	if err != nil {
		return err
	}
	return s.change(a.ResponsibilityID, func(c *change) error {
		res, err := c.tx.Exec(`UPDATE responsibility_approvals SET settled_at=? WHERE id=? AND status='approved' AND settled_at IS NULL`, c.now, aid)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return errSkip
		}
		fresh, err := Storage.RespEvent(c.tx, c.r.ID, a.RunID, "approval_settled", "settled:"+aid, "{}", c.now)
		if err != nil {
			return err
		}
		if !fresh {
			return errSkip
		}
		if a.Status != Storage.ApprovalApproved {
			return errors.New("action was not approved")
		}
		var msg, status string
		err = c.tx.QueryRow(`SELECT coalesce(rec.message_id,''),act.status FROM actions act LEFT JOIN action_receipts rec ON act.id=rec.action_id WHERE act.id=? AND act.agent_id=?`, a.ActionID, c.r.AgentID).Scan(&msg, &status)
		if err != nil {
			return err
		}
		if msg == "" && (status == "running" || status == "requested") {
			if _, err = c.tx.Exec(`UPDATE actions SET status='unknown',updated_at=? WHERE id=? AND status IN ('requested','running')`, c.now, a.ActionID); err != nil {
				return err
			}
		}
		var latest string
		if err := c.tx.QueryRow(`SELECT id FROM responsibility_approvals WHERE responsibility_id=? ORDER BY rowid DESC LIMIT 1`, c.r.ID).Scan(&latest); err != nil {
			return err
		}
		if latest == aid && c.from == Storage.RespWaitingApproval {
			if msg != "" {
				if err = c.move(Storage.RespActive, ""); err != nil {
					return err
				}
			} else {
				reason := "send_unconfirmed"
				if status == "failed" {
					reason = "send_failed"
				}
				if err = c.move(Storage.RespBlocked, reason); err != nil {
					return err
				}
			}
		}
		c.notice = "approved"
		c.approval = aid
		c.action = a.ActionID
		return settleCard(c, aid, "approved")
	})
}

// Historical cards settle from durable approval/receipt state, including
// revocation, expiry and outcomes recovered after restart.
type ApprovalView struct {
	Status  string             `json:"status"`
	Receipt string             `json:"receipt"`
	Email   Chat.ApprovalEmail `json:"email"`
}

func (s *Service) Approval(id string) (ApprovalView, error) {
	done, err := s.enter()
	if err != nil {
		return ApprovalView{}, err
	}
	defer done()
	q := s.db().SQL()
	a, err := Storage.ReadApproval(q, id)
	if err != nil {
		return ApprovalView{}, err
	}
	v := ApprovalView{Status: a.Status}
	if a.PayloadHash != fingerprint(a.ActionKind, a.PayloadJSON) {
		v.Status = "revoked"
		return v, nil
	}
	if err = json.Unmarshal([]byte(a.PayloadJSON), &v.Email); err != nil {
		return v, err
	}
	if a.ActionID != "" {
		err = q.QueryRow(`SELECT coalesce(r.message_id,''),a.status FROM actions a LEFT JOIN action_receipts r ON a.id=r.action_id WHERE a.id=?`, a.ActionID).Scan(&v.Receipt, &v.Status)
		if errors.Is(err, sql.ErrNoRows) {
			v.Status = "unknown"
			err = nil
		}
		if v.Receipt != "" {
			v.Status = "sent"
		} else if v.Status == "running" || v.Status == "requested" {
			v.Status = "sending"
		} else if v.Status == "succeeded" {
			v.Status = "unknown"
		}
	}
	return v, err
}
