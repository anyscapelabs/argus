// Package Responsibility runs finite, evidence-backed goals outside chat.
package Responsibility

import (
	"database/sql"
	"fmt"
	"github.com/anyscapelabs/argus/Storage"
)

func Allowed(from, to string) bool {
	if !Storage.ResponsibilityStatusValid(from) || Storage.ResponsibilityTerminal(from) || from == to {
		return false
	}
	if to == Storage.RespCancelled {
		return true
	}
	switch from {
	case Storage.RespDraft, Storage.RespBlocked:
		return to == Storage.RespActive
	case Storage.RespActive:
		return to == Storage.RespWaiting || to == Storage.RespWaitingApproval || to == Storage.RespPaused || to == Storage.RespBlocked || to == Storage.RespCompleted
	case Storage.RespWaiting, Storage.RespWaitingApproval:
		return to == Storage.RespActive || to == Storage.RespPaused || to == Storage.RespBlocked
	case Storage.RespPaused:
		return to == Storage.RespActive || to == Storage.RespWaiting
	}
	return false
}

// A change owns one transaction: its event, approval, chat notice, next due
// time and version either all commit or none do. UI signals follow commit.
type change struct {
	tx                       *sql.Tx
	r                        Storage.Responsibility
	from                     string
	now                      int64
	run                      string
	notice, approval, action string
	delivery                 *delivery
}

func (c *change) move(to, reason string) error {
	if !Allowed(c.r.Status, to) {
		return fmt.Errorf("cannot move from %s to %s", c.r.Status, to)
	}
	prev := c.r.Status
	c.r.Status = to
	c.r.StatusReason = reason
	c.r.PausedFrom = ""
	switch to {
	case Storage.RespPaused:
		c.r.PausedFrom = prev
	case Storage.RespWaitingApproval:
		c.notice = "blocked"
		c.r.NextRunAt = nil
	case Storage.RespBlocked:
		c.notice = "blocked"
		c.r.NextRunAt = nil
	case Storage.RespActive:
		c.r.NextRunAt = &c.now
	case Storage.RespCompleted:
		c.r.NextRunAt = nil
		c.r.CompletedAt = &c.now
	case Storage.RespCancelled:
		c.notice = "cancelled"
		c.r.NextRunAt = nil
	}
	if to == Storage.RespCancelled || to == Storage.RespPaused {
		ids, err := Storage.RespIDs(c.tx, `SELECT id FROM responsibility_approvals WHERE responsibility_id=? AND status='pending'`, c.r.ID)
		if err != nil {
			return err
		}
		for _, aid := range ids {
			if err = settleCard(c, aid, "revoked"); err != nil {
				return err
			}
		}
		_, err = c.tx.Exec(`UPDATE responsibility_approvals SET status='revoked',resolved_at=? WHERE responsibility_id=? AND status='pending'`, c.now, c.r.ID)
		if err != nil {
			return err
		}
	}
	return nil
}
func (c *change) event(kind, key string, payload any) error {
	_, err := Storage.RespEvent(c.tx, c.r.ID, c.run, kind, key, jsonText(payload), c.now)
	return err
}
func (c *change) save() error {
	c.r.UpdatedAt = c.now
	if err := Storage.SaveResponsibility(c.tx, &c.r, c.from); err != nil {
		return err
	}
	if c.r.Status != c.from {
		if err := c.event("transition", fmt.Sprintf("state:%s:%d", c.r.ID, c.r.Version), map[string]string{"from": c.from, "to": c.r.Status}); err != nil {
			return err
		}
	}
	if c.notice != "" {
		var err error
		c.delivery, err = writeNotice(c)
		return err
	}
	return nil
}
func (s *Service) change(id string, fn func(*change) error) error {
	var c change
	err := s.db().WithTx(func(tx *sql.Tx) error {
		r, err := Storage.ReadResponsibility(tx, id)
		if err != nil {
			return err
		}
		c = change{tx: tx, r: r, from: r.Status, now: s.now().UnixMilli()}
		if err = fn(&c); err != nil {
			return err
		}
		return c.save()
	})
	if err == nil {
		s.publish(c.r, c.delivery)
	}
	return err
}
