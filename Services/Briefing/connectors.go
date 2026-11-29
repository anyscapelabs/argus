package Briefing

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/anyscapelabs/argus/Services/MCP"
)

type connection struct{ id, email string }
type readTool func(context.Context, string, map[string]any, any) error

// Resolve only known reads on the connection's own authenticated session.
// Adapt query/q and snake/camel case to the connector's published schema.
func reader(ctx context.Context, m *MCP.Service, server, id string) (readTool, error) {
	if m == nil || m.Manager() == nil {
		return nil, errors.New("connector unavailable")
	}
	client, e := m.Manager().GetConnectionClient(ctx, server, id)
	if e != nil {
		return nil, e
	}
	tools := client.ToolsContext(ctx)
	return func(ctx context.Context, op string, args map[string]any, out any) error {
		var names []string
		switch server + ":" + op {
		case "gmail:search":
			names = []string{"list_messages", "search_messages"}
		case "gmail:thread":
			names = []string{"get_thread"}
		case "google-calendar:events":
			names = []string{"list_events"}
		default:
			return errors.New("not a briefing read")
		}
		for _, name := range names {
			for _, t := range tools {
				if t.Name != name {
					continue
				}
				var schema struct {
					Properties map[string]json.RawMessage `json:"properties"`
				}
				if json.Unmarshal(t.InputSchema, &schema) != nil {
					continue
				}
				params := map[string]any{}
				mapped := map[string]bool{}
				for k := range schema.Properties {
					key := strings.ToLower(strings.ReplaceAll(k, "_", ""))
					if key == "query" {
						key = "q"
					}
					if key == "threadid" {
						key = "id"
					}
					if key == "pagesize" || key == "limit" {
						key = "maxresults"
					}
					for p, v := range args {
						if strings.ToLower(p) == key {
							params[k] = v
							mapped[key] = true
						}
					}
				}
				// An unfamiliar schema must not turn a bounded inbox/calendar read
				// into an unfiltered request for the whole account.
				need := map[string][]string{"search": {"q", "maxresults"}, "thread": {"id", "format"}, "events": {"calendarid", "timemin", "timemax", "maxresults"}}[op]
				if args["updatedMin"] != nil {
					need = append(need, "updatedmin")
				}
				if !slices.ContainsFunc(need, func(k string) bool { return !mapped[k] }) {
					raw, err := client.CallJSON(ctx, name, text(params))
					if err != nil {
						return err
					}
					if len(raw) > 4<<20 {
						return errors.New("connector response too large")
					}
					return json.Unmarshal([]byte(raw), out)
				}
			}
		}
		return errors.New("required read tool is unavailable")
	}, nil
}
func (s *Service) connections(ctx context.Context, server string) ([]connection, error) {
	rows, e := s.core.DB.SQL().QueryContext(ctx, `SELECT id,account_email FROM mcp_connections WHERE server_id=? AND status='connected' ORDER BY id`, server)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []connection
	for rows.Next() {
		var c connection
		if e = rows.Scan(&c.id, &c.email); e != nil {
			return nil, e
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
func (s *Service) external(server string) collector {
	return func(ctx context.Context, w window) ([]Fact, error) {
		cs, e := s.connections(ctx, server)
		if e != nil {
			return nil, e
		}
		var out []Fact
		var partial error
		limit := maxEmails
		if server == "google-calendar" {
			limit = maxEvents
		}
		for _, c := range cs {
			if limit <= 0 || ctx.Err() != nil {
				break
			}
			r, err := s.reader(ctx, server, c.id)
			if err != nil {
				partial = err
				continue
			}
			var fs []Fact
			if server == "gmail" {
				fs, err = s.mail(ctx, c, r, w, &limit)
			} else {
				fs, err = calendar(ctx, c, r, w, &limit)
			}
			out = append(out, fs...)
			if err != nil {
				partial = err
			}
		}
		return out, partial
	}
}

type eventTime struct{ DateTime, Date string }

func (t eventTime) value(loc *time.Location) time.Time {
	if t.DateTime != "" {
		v, _ := time.Parse(time.RFC3339, t.DateTime)
		return v.In(loc)
	}
	v, _ := time.ParseInLocation(time.DateOnly, t.Date, loc)
	return v
}

type event struct {
	ID, Summary, Status, HTMLLink, Updated, Created string
	Start, End                                      eventTime
	Attendees                                       []struct {
		Email, DisplayName, ResponseStatus string
		Self                               bool
	}
}

func calendar(ctx context.Context, c connection, read readTool, w window, remaining *int) ([]Fact, error) {
	seen := map[string]bool{}
	var out []Fact
	for _, changes := range []bool{false, true} {
		if *remaining <= 0 {
			break
		}
		args := map[string]any{"calendarId": "primary", "timeMin": midnight(w.day).Format(time.RFC3339), "timeMax": w.end.Format(time.RFC3339), "maxResults": *remaining, "singleEvents": true, "showDeleted": true}
		if changes {
			args["updatedMin"] = w.since.Format(time.RFC3339)
			args["timeMin"] = w.since.Format(time.RFC3339)
		}
		var res struct {
			Items  []event
			Events []event
		}
		if e := read(ctx, "events", args, &res); e != nil {
			return out, e
		}
		entries := append(res.Items, res.Events...)
		entries = entries[:min(*remaining, len(entries))]
		*remaining -= len(entries)
		for _, v := range entries {
			if v.ID == "" || seen[v.ID] {
				continue
			}
			at := v.Start.value(w.day.Location())
			upd, _ := time.Parse(time.RFC3339, v.Updated)
			changed := upd.After(w.since) && !upd.After(w.now) && v.Updated != v.Created
			if changes && !changed {
				continue
			}
			if v.Status == "cancelled" && !changed {
				continue
			}
			if !at.IsZero() && !at.Before(w.end) {
				continue
			}
			if !changes && v.Status != "cancelled" && at.Before(midnight(w.day)) && !v.End.value(w.day.Location()).After(midnight(w.day)) {
				continue
			}
			f := Fact{Kind: "meeting", Source: "calendar", Ref: c.id + ":" + v.ID, Title: clip(v.Summary, 160), Link: Link{Kind: "calendar", ID: v.ID}}
			if f.Title == "" {
				f.Title = "Calendar event"
			}
			when := "All day"
			if !at.IsZero() {
				f.At = at.UnixMilli()
				if v.Start.DateTime != "" {
					when = at.Format("Mon 15:04")
				}
			}
			f.Detail = when
			switch {
			case v.Status == "cancelled":
				f.Kind = "event_cancelled"
				f.Detail = "Cancelled."
			case changed:
				f.Kind = "event_changed"
				f.Detail = "Updated: " + when
			}
			for _, a := range v.Attendees {
				if len(f.Attendees) >= 12 {
					break
				}
				n := a.DisplayName
				if n == "" {
					n = a.Email
				}
				if n != "" {
					f.Attendees = append(f.Attendees, clip(n, 80))
				}
			}
			if len(f.Attendees) > 0 {
				f.Detail += " · " + strings.Join(f.Attendees, ", ")
			}
			u, err := url.Parse(v.HTMLLink)
			if err == nil && u.Scheme == "https" && (u.Host == "calendar.google.com" || u.Host == "www.google.com") {
				f.Link.URL = u.String()
			} else {
				f.Link.URL = "https://calendar.google.com/calendar/event?eid=" + base64.RawURLEncoding.EncodeToString([]byte(v.ID+" "+c.email))
			}
			out = append(out, f)
			seen[v.ID] = true
		}
	}
	return out, nil
}

type message struct {
	ID, ThreadID, Snippet string
	InternalDate          json.Number
	LabelIDs              []string
	Payload               struct {
		Headers []struct{ Name, Value string }
	}
}

func (m message) header(k string) string {
	for _, h := range m.Payload.Headers {
		if strings.EqualFold(h.Name, k) {
			return h.Value
		}
	}
	return ""
}
func (m message) sentBy(email string) bool {
	a, e := mail.ParseAddress(m.header("From"))
	return slices.Contains(m.LabelIDs, "SENT") || (email != "" && e == nil && strings.EqualFold(a.Address, email))
}
func gmailURL(email, id string) string {
	return "https://mail.google.com/mail/?authuser=" + url.QueryEscape(email) + "#all/" + url.PathEscape(id)
}
func (s *Service) mail(ctx context.Context, c connection, read readTool, w window, remaining *int) ([]Fact, error) {
	var list struct{ Messages []message }
	query := fmt.Sprintf("in:inbox is:unread after:%d before:%d", w.since.Unix(), w.end.Unix())
	if e := read(ctx, "search", map[string]any{"q": query, "maxResults": *remaining, "userId": "me"}, &list); e != nil {
		return nil, e
	}
	seen := map[string]bool{}
	var out []Fact
	var partial error
	hits := list.Messages[:min(*remaining, len(list.Messages))]
	*remaining -= len(hits)
	for _, hit := range hits {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		if hit.ThreadID == "" || seen[hit.ThreadID] {
			continue
		}
		seen[hit.ThreadID] = true
		var thread struct{ Messages []message }
		if e := read(ctx, "thread", map[string]any{"id": hit.ThreadID, "format": "metadata", "userId": "me", "metadataHeaders": []string{"From", "Subject", "List-Unsubscribe", "Auto-Submitted", "Precedence"}}, &thread); e != nil {
			partial = e
			continue
		}
		if len(thread.Messages) == 0 {
			continue
		}
		m, ok := message{}, false
		for _, v := range thread.Messages {
			ts, _ := strconv.ParseInt(v.InternalDate.String(), 10, 64)
			if ts <= w.since.UnixMilli() || ts >= w.end.UnixMilli() || !slices.Contains(v.LabelIDs, "UNREAD") || !slices.Contains(v.LabelIDs, "INBOX") {
				continue
			}
			m = v
			ok = true
		}
		if !ok {
			continue
		}
		at, _ := m.InternalDate.Int64()
		f := Fact{Source: "gmail", Kind: "mail", Ref: c.id + ":" + m.ID, Title: clip(m.header("Subject"), 160), Sender: clip(m.header("From"), 160), Snippet: clip(m.Snippet, 240), At: at, Started: thread.Messages[0].sentBy(c.email), LastSent: thread.Messages[len(thread.Messages)-1].sentBy(c.email), Link: Link{Kind: "gmail", ID: hit.ThreadID, URL: gmailURL(c.email, hit.ThreadID)}}
		if f.Title == "" {
			f.Title = "Email without a subject"
		}
		from := strings.ToLower(f.Sender)
		auto := strings.ToLower(m.header("Auto-Submitted"))
		f.Bulk = m.header("List-Unsubscribe") != "" || (auto != "" && auto != "no") || slices.Contains(m.LabelIDs, "CATEGORY_PROMOTIONS") || strings.Contains(from, "noreply") || strings.Contains(from, "no-reply") || slices.Contains([]string{"bulk", "list", "junk"}, strings.ToLower(m.header("Precedence")))
		if a, e := mail.ParseAddress(f.Sender); e == nil {
			err := s.core.DB.SQL().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM actions a JOIN action_receipts r ON r.action_id=a.id JOIN json_each(a.request_json,'$.to') p WHERE a.connection_id=? AND lower(p.value)=lower(?))`, c.id, a.Address).Scan(&f.Known)
			if err != nil {
				return out, err
			}
		}
		f.Detail = "From " + f.Sender
		out = append(out, f)
	}
	return out, partial
}
