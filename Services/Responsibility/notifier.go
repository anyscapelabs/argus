package Responsibility

import (
	"errors"
	"fmt"
	"github.com/anyscapelabs/argus/Protocol"
	"github.com/anyscapelabs/argus/Services/Shared"
	"github.com/anyscapelabs/argus/Storage"
	"strings"
	"time"
)

type card struct {
	Kind             string `json:"kind"`
	ResponsibilityID string `json:"responsibility_id"`
	ApprovalID       string `json:"approval_id,omitempty"`
	ActionID         string `json:"action_id,omitempty"`
	Receipt          string `json:"receipt,omitempty"`
	Reason           string `json:"reason,omitempty"`
	Count            int    `json:"count,omitempty"`
}
type delivery struct {
	id, text string
	folded   bool
}

var reasons = map[string]string{
	"account_budget": "The account's daily budget is spent. Resume after the daily reset.",
	"stuck":          "Argus is stuck on this after three unsuccessful runs.",
	"reconnect":      "Reconnect the account, then resume.", "permission": "A permission is required; the action was held.",
	"approval_expired": "The approval expired.", "payload_changed": "The draft changed. A new approval is required.",
	"send_failed":      "The approved email failed to send.",
	"send_unconfirmed": "Check Gmail before resuming.", "model_price": "Choose a model with known input and output prices, then resume.",
}

// Settle the existing card's compact history line without posting a message
// or advancing the unread counter. Its UI reads the approval row itself.
func settleCard(c *change, aid, status string) error {
	_, err := c.tx.Exec(`UPDATE messages SET text=? WHERE agent_id=? AND kind='responsibility_notice' AND json_extract(json_extract(blocks_json,'$[0].text'),'$.approval_id')=? AND json_extract(json_extract(blocks_json,'$[0].text'),'$.kind')='blocked'`, fmt.Sprintf("%s: email approval %s.", c.r.Title, status), c.r.AgentID, aid)
	return err
}

func writeNotice(c *change) (*delivery, error) {
	r := c.r
	v := card{Kind: c.notice, ResponsibilityID: r.ID, ApprovalID: c.approval, ActionID: c.action, Reason: r.StatusReason}
	var text string
	switch c.notice {
	case "blocked":
		if r.Status == Storage.RespWaitingApproval {
			a, err := Storage.ReadApproval(c.tx, c.approval)
			if err != nil {
				return nil, err
			}
			text = fmt.Sprintf("%s is waiting for approval: %s.", r.Title, a.Summary)
		} else if r.Status == Storage.RespBlocked {
			reason := reasons[r.StatusReason]
			if reason == "" {
				reason = "Your input is needed before continuing."
			}
			text = r.Title + ": " + reason
		} else {
			return nil, errors.New("not a blocked transition")
		}
	case "cancelled":
		if r.Status != Storage.RespCancelled {
			return nil, errors.New("not cancelled")
		}
		text = fmt.Sprintf("Stopped: %s (%s).", r.Title, r.StatusReason)
	case "approved":
		var status string
		if err := c.tx.QueryRow(`SELECT coalesce(p.message_id,''),a.status FROM responsibility_approvals ap JOIN actions a ON ap.action_id=a.id LEFT JOIN action_receipts p ON p.action_id=a.id WHERE ap.status='approved' AND ap.id=? AND ap.responsibility_id=? AND a.id=?`, c.approval, r.ID, c.action).Scan(&v.Receipt, &status); err != nil {
			return nil, err
		}
		switch {
		case v.Receipt != "":
			text = fmt.Sprintf("%s: sent one email. Gmail receipt: %s.", r.Title, v.Receipt)
		case status == "failed":
			text = r.Title + ": the approved email failed to send."
		default:
			text = r.Title + ": the approved send could not be confirmed. Check Gmail."
		}
	default:
		return nil, errors.New("this transition is silent")
	}
	text = strings.Join(strings.Fields(text), " ")
	key := fmt.Sprintf("notice:%s:%s:%d", r.ID, r.Status, r.Version)
	fresh, err := Storage.RespEvent(c.tx, r.ID, c.run, "notice", key, jsonText(v), c.now)
	if !fresh || err != nil {
		return nil, err
	}
	since := c.now - millis(time.Hour)
	ids, err := Storage.RespIDs(c.tx, `SELECT id FROM messages WHERE agent_id=? AND kind='responsibility_notice' AND created_at>? ORDER BY seq DESC LIMIT ?`, r.AgentID, since, MaxNoticesPerAgentPerHour)
	if err != nil {
		return nil, err
	}
	d := delivery{id: id("notice_"), text: text}
	if len(ids) >= MaxNoticesPerAgentPerHour {
		d.folded = true
		d.id = ids[0]
		var count int
		if err = c.tx.QueryRow(`SELECT count(DISTINCT e.responsibility_id) FROM responsibility_events e JOIN responsibilities r ON r.id=e.responsibility_id WHERE r.agent_id=? AND e.type='notice' AND e.created_at>?`, r.AgentID, since).Scan(&count); err != nil {
			return nil, err
		}
		v = card{Kind: "digest", Count: count}
		d.text = fmt.Sprintf("%d responsibilities have updates. Open Responsibilities to review them.", count)
	}
	blocks := jsonText([]Protocol.Block{{Type: Protocol.BlockText, Text: jsonText(v)}})
	if d.folded {
		_, err = c.tx.Exec(`UPDATE messages SET text=?,blocks_json=? WHERE id=?`, d.text, blocks, d.id)
	} else {
		// Allocate inside this transaction from the same sequence as chat. This
		// also respects sequences already reserved by a concurrent interactive send.
		var seq int
		err = c.tx.QueryRow(`INSERT INTO seq_counters(agent_id,next_seq) SELECT ?,coalesce(max(seq),0)+2 FROM messages WHERE agent_id=? ON CONFLICT(agent_id) DO UPDATE SET next_seq=max(seq_counters.next_seq+1,excluded.next_seq) RETURNING next_seq-1`, r.AgentID, r.AgentID).Scan(&seq)
		if err == nil {
			_, err = c.tx.Exec(`INSERT INTO messages(id,agent_id,seq,role,kind,text,blocks_json,status,created_at,completed_at) VALUES(?,?,?,'assistant','responsibility_notice',?,?,'complete',?,?)`, d.id, r.AgentID, seq, d.text, blocks, c.now, c.now)
		}
	}
	return &d, err
}
func (s *Service) deliver(agent string, d delivery) {
	if d.folded{s.core.EmitEvent(Shared.EventChatMessage,map[string]any{"agent_id":agent,"message_id":d.id,"kind":Storage.MessageKindResponsibilityNotice,"folded":true});return}
	s.core.MessageReceived(agent,d.id,Shared.ResponsibilityArrival,false)
}
