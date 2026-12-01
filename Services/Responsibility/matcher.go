package Responsibility

import (
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/anyscapelabs/argus/Services/Shared"
	"github.com/anyscapelabs/argus/Storage"
	"log"
	"slices"
	"strings"
)

var filterFields = map[string][]string{Shared.EventGmailEmailReceived: {"from", "thread_id", "connection_id"}, Shared.EventUserReplied: {"responsibility_id"}, Shared.EventMCPConnected: {"server_id", "connection_id"}, Shared.EventApprovalResolved: {"approval_id", "status", "responsibility_id"}}

func validateFilter(event string, filter map[string]string) error {
	keys, ok := filterFields[event]
	if !ok {
		return errors.New("unsupported wake event")
	}
	for k, v := range filter {
		if !slices.Contains(keys, k) || !validText(v, 1, 320) || strings.ContainsAny(v, "*?\r\n") {
			return errors.New("use an exact event filter")
		}
	}
	if event == Shared.EventGmailEmailReceived && ((filter["from"] == "" && filter["thread_id"] == "") || (filter["from"] != "" && !address(filter["from"]))) {
		return errors.New("Gmail requires a specific sender address or thread ID")
	}
	return nil
}
func (s *Service) onEvent(name string, data any) {
	if name == Shared.EventChatRunFinished || name == Shared.EventResponsibilityFlag {
		s.poke.Poke()
		if name == Shared.EventResponsibilityFlag && !s.enabled() {
			s.cancelFlights("")
		}
		return
	}
	if _, ok := filterFields[name]; !ok {
		return
	}
	p, ok := data.(map[string]string)
	if !ok || p["id"] == "" || p["agent_id"] == "" {
		return
	}
	// May be called synchronously from Approve, which already holds a tenant
	// read lease. Never wait for a pending tenant switch from this callback.
	if !s.tenant.TryRLock() {
		return
	}
	defer s.tenant.RUnlock()
	if s.draining.Load() || s.ctx.Err() != nil || !s.enabled() {
		return
	}
	if err := s.match(name, p); err != nil {
		log.Printf("responsibility event %s: %v", name, err)
	}
}
func (s *Service) match(name string, p map[string]string) error {
	q := s.db().SQL()
	ids, err := Storage.RespIDs(q, `SELECT DISTINCT t.responsibility_id FROM responsibility_triggers t JOIN responsibilities r ON r.id=t.responsibility_id WHERE t.type='event' AND t.active AND t.event=? AND r.agent_id=? AND r.status IN ('active','waiting')`, name, p["agent_id"])
	if err != nil {
		return err
	}
	for _, rid := range ids {
		if target := p["responsibility_id"]; target != "" && target != rid {
			continue
		}
		var changed *Storage.Responsibility
		err = s.db().WithTx(func(tx *sql.Tx) error {
			r, err := Storage.ReadResponsibility(tx, rid)
			if err != nil {
				return err
			}
			if r.Status != Storage.RespWaiting && r.Status != Storage.RespActive {
				return nil
			}
			ts, err := Storage.RespTriggers(tx, rid)
			if err != nil {
				return err
			}
			now := s.now().UnixMilli()
			for _, t := range ts {
				if !t.Active || t.Event != name || (p["trigger_id"] != "" && p["trigger_id"] != t.ID) {
					continue
				}
				var f map[string]string
				if json.Unmarshal([]byte(t.FilterJSON), &f) != nil || validateFilter(name, f) != nil {
					continue
				}
				matches := true
				for k, v := range f {
					if (k == "from" && !strings.EqualFold(p[k], v)) || (k != "from" && p[k] != v) {
						matches = false
						break
					}
				}
				if !matches {
					continue
				}
				fresh, err := Storage.RespEvent(tx, rid, "", "event", rid+":"+name+":"+p["connection_id"]+":"+p["id"], jsonText(p), now)
				if err != nil || !fresh {
					return err
				}
				var last *int64
				if err = tx.QueryRow(`SELECT max(created_at) FROM responsibility_events WHERE responsibility_id=? AND type='wake'`, rid).Scan(&last); err != nil {
					return err
				}
				if last != nil && now-*last < EventDebounceSeconds*1000 {
					return nil
				}
				if _, err = tx.Exec(`UPDATE responsibility_triggers SET last_fired_at=? WHERE id=?`, now, t.ID); err != nil {
					return err
				}
				c := change{tx: tx, r: r, from: r.Status, now: now}
				if err = c.event("wake", "wake:"+rid+":"+t.ID+":"+p["id"], p); err != nil {
					return err
				}
				if r.Status == Storage.RespWaiting {
					if err = c.move(Storage.RespActive, ""); err != nil {
						return err
					}
				}
				c.r.NextRunAt = &now
				if err = c.save(); err != nil {
					return err
				}
				changed = &c.r
				break
			}
			return nil
		})
		if err != nil {
			return err
		}
		if changed != nil {
			s.publish(*changed, nil)
		}
	}
	return nil
}
