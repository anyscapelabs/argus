package Responsibility

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/anyscapelabs/argus/Services/MCP"
	"github.com/anyscapelabs/argus/Services/Shared"
	"github.com/anyscapelabs/argus/Storage"
	"io"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"
)

type mailbox struct{ trigger, goal, agent string }
type historyStream struct{ conn, cursor string }

// The history cursor is owned by the trigger/connection pair and purged with
// it. A new subscription starts at the current profile historyId. Never fetch
// message bodies: only inbound messageAdded IDs and the From metadata header.
func (s *Service) pollGmail(parent context.Context) (bool, error) {
	q := s.db().SQL()
	rows, err := q.Query(`SELECT t.id,r.id,r.agent_id,m.id,coalesce(j.value,'') FROM responsibility_triggers t
		JOIN responsibilities r ON r.id=t.responsibility_id JOIN agent_connections b ON b.agent_id=r.agent_id
		JOIN mcp_connections m ON m.id=b.connection_id LEFT JOIN json_each(t.cursor_json) j ON j.key=m.id
		WHERE t.active AND t.event='gmail.email_received' AND r.status IN ('active','waiting') AND m.server_id='gmail' AND m.status='connected'
		AND (coalesce(json_extract(t.filter_json,'$.connection_id'),'')='' OR json_extract(t.filter_json,'$.connection_id')=m.id)`)
	if err != nil {
		return false, err
	}
	subs := map[historyStream][]mailbox{}
	for rows.Next() {
		var m mailbox
		var stream historyStream
		if err = rows.Scan(&m.trigger, &m.goal, &m.agent, &stream.conn, &stream.cursor); err != nil {
			rows.Close()
			return false, err
		}
		subs[stream] = append(subs[stream], m)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	var failures []error
	for stream, group := range subs {
		if ctx.Err() != nil {
			break
		}
		client, err := s.gmailClient(ctx, stream.conn)
		if err != nil {
			for _, m := range group {
				if e := s.blockMailbox(m); e != nil {
					failures = append(failures, e)
				}
			}
			continue
		}
		next, err := readHistory(ctx, client, stream.cursor, func(id, thread, from string) error {
			for _, m := range group {
				if e := s.match(Shared.EventGmailEmailReceived, map[string]string{"id": id, "thread_id": thread, "from": from, "connection_id": stream.conn, "agent_id": m.agent, "responsibility_id": m.goal, "trigger_id": m.trigger}); e != nil {
					return e
				}
			}
			return nil
		})
		if err != nil {
			if errors.Is(err, errReconnect) {
				for _, m := range group {
					if e := s.blockMailbox(m); e != nil {
						failures = append(failures, e)
					}
				}
				continue
			}
			failures = append(failures, err)
			continue
		}
		for _, m := range group {
			if next == "" {
				continue
			}
			_, err = q.Exec(`UPDATE responsibility_triggers SET cursor_json=json_patch(cursor_json,json_object(?,?)) WHERE id=? AND active`, stream.conn, next, m.trigger)
			if err != nil {
				return true, err
			}
		}
	}
	return len(subs) > 0, errors.Join(failures...)
}
func (s *Service) blockMailbox(m mailbox) error {
	err := s.change(m.goal, func(c *change) error {
		if c.from != Storage.RespActive && c.from != Storage.RespWaiting {
			return errSkip
		}
		return c.move(Storage.RespBlocked, "reconnect")
	})
	if errors.Is(err, errSkip) {
		return nil
	}
	return err
}
func (s *Service) gmailClient(ctx context.Context, id string) (*http.Client, error) {
	if s.mailClient != nil {
		return s.mailClient(ctx, id)
	}
	return MCP.GoogleHTTPClient(ctx, "gmail", id)
}
func readHistory(ctx context.Context, client *http.Client, cursor string, emit func(string, string, string) error) (string, error) {
	get := func(path string, v any) error {
		req, err := http.NewRequestWithContext(ctx, "GET", "https://gmail.googleapis.com/gmail/v1/users/me/"+path, nil)
		if err != nil {
			return err
		}
		res, err := client.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode == http.StatusUnauthorized {
			return errReconnect
		}
		if res.StatusCode == 404 {
			return sql.ErrNoRows
		}
		if res.StatusCode != 200 {
			return fmt.Errorf("Gmail returned %d", res.StatusCode)
		}
		return json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(v)
	}
	baseline := func() (string, error) {
		var p struct {
			HistoryID string `json:"historyId"`
		}
		err := get("profile", &p)
		return p.HistoryID, err
	}
	if cursor == "" {
		return baseline()
	}
	page := ""
	for {
		params := url.Values{"historyTypes": {"messageAdded"}, "startHistoryId": {cursor}, "labelId": {"INBOX"}, "maxResults": {"100"}}
		if page != "" {
			params.Set("pageToken", page)
		}
		var h struct {
			HistoryID string `json:"historyId"`
			Next      string `json:"nextPageToken"`
			History   []struct {
				Added []struct {
					Message struct {
						ID       string
						ThreadID string `json:"threadId"`
					}
				} `json:"messagesAdded"`
			}
		}
		if err := get("history?"+params.Encode(), &h); errors.Is(err, sql.ErrNoRows) {
			return baseline()
		} else if err != nil {
			return "", err
		}
		for _, entry := range h.History {
			for _, a := range entry.Added {
				var msg struct {
					Payload struct {
						Headers []struct{ Name, Value string }
					}
				}
				if err := get("messages/"+url.PathEscape(a.Message.ID)+"?format=metadata&metadataHeaders=From", &msg); errors.Is(err, sql.ErrNoRows) {
					continue
				} else if err != nil {
					return "", err
				}
				from := ""
				for _, header := range msg.Payload.Headers {
					if strings.EqualFold(header.Name, "from") {
						if parsed, e := mail.ParseAddress(header.Value); e == nil {
							from = parsed.Address
						}
					}
				}
				if err := emit(a.Message.ID, a.Message.ThreadID, from); err != nil {
					return "", err
				}
			}
		}
		if h.Next == "" {
			return h.HistoryID, nil
		}
		page = h.Next
	}
}
