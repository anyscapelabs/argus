package Briefing

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/mail"
	"net/url"
	"slices"
	"sort"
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

// composioReader adapts Composio toolkit calls to the same readTool contract
// the native MCP reader exposes. mail() and calendar() stay unchanged: the
// adapter translates their Gmail/Calendar operations and reshapes Composio's
// JSON into the message/event structures those readers already parse.
func composioReader(client *MCP.Composio, server string, tools []MCP.RemoteTool) readTool {
	searchSlug := composioPick(tools, "GMAIL_FETCH_EMAILS", func(n string) bool {
		return strings.Contains(n, "GMAIL") && strings.Contains(n, "FETCH") && strings.Contains(n, "EMAIL")
	})
	threadSlug := composioGmailThreadSlug(tools)
	eventsSlug := composioCalendarSlug(tools)
	switch server {
	case "gmail":
		log.Printf("briefing: composio gmail search=%s thread=%s", searchSlug, threadSlug)
	case "google-calendar":
		log.Printf("briefing: composio calendar events=%s", eventsSlug)
	}
	searchTool, _ := composioLookup(tools, searchSlug)
	threadTool, _ := composioLookup(tools, threadSlug)
	eventsTool, _ := composioLookup(tools, eventsSlug)
	cache := map[string][]message{}
	messageIDs := map[string]string{}
	return func(ctx context.Context, op string, args map[string]any, out any) error {
		switch server + ":" + op {
		case "gmail:search":
			query, _ := args["q"].(string)
			limit := intArg(args["maxResults"], maxEmails)
			raw, err := composioCall(ctx, client, searchSlug, composioSearchArgs(searchTool, query, limit))
			if err != nil {
				return err
			}
			msgs := composioMessages(composioDecode(raw))
			for _, m := range msgs {
				if m.ThreadID == "" {
					continue
				}
				cache[m.ThreadID] = append(cache[m.ThreadID], m)
				if messageIDs[m.ThreadID] == "" {
					messageIDs[m.ThreadID] = m.ID
				}
			}
			return composioAssign(out, struct{ Messages []message }{Messages: msgs})
		case "gmail:thread":
			id, _ := args["id"].(string)
			if strings.Contains(strings.ToUpper(threadSlug), "MESSAGE") && !strings.Contains(strings.ToUpper(threadSlug), "THREAD") && messageIDs[id] != "" {
				id = messageIDs[id]
			}
			raw, err := composioCall(ctx, client, threadSlug, composioThreadArgs(threadTool, id))
			var msgs []message
			if err == nil {
				msgs = composioMergeThread(composioMessages(composioDecode(raw)), cache[id])
			}
			if len(msgs) == 0 {
				if cached := cache[id]; len(cached) > 0 {
					msgs = append([]message(nil), cached...)
				} else if err != nil {
					return err
				}
			}
			return composioAssign(out, struct{ Messages []message }{Messages: msgs})
		case "google-calendar:events":
			raw, err := composioCall(ctx, client, eventsSlug, composioCalendarArgs(eventsTool, args))
			if err != nil {
				return err
			}
			return composioAssign(out, struct {
				Items  []event
				Events []event
			}{Items: composioEvents(composioDecode(raw))})
		default:
			return errors.New("not a briefing read")
		}
	}
}

func composioCall(ctx context.Context, client *MCP.Composio, slug string, args map[string]any) (string, error) {
	encoded := "{}"
	if len(args) > 0 {
		b, err := json.Marshal(args)
		if err != nil {
			return "", err
		}
		encoded = string(b)
	}
	raw, err := client.CallTool(ctx, slug, encoded)
	if err != nil {
		return "", err
	}
	if len(raw) > 8<<20 {
		return "", errors.New("connector response too large")
	}
	return raw, nil
}

func composioAssign(out, value any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(body, out)
}

func composioLookup(tools []MCP.RemoteTool, name string) (MCP.RemoteTool, bool) {
	for _, t := range tools {
		if strings.EqualFold(t.Name, name) {
			return t, true
		}
	}
	return MCP.RemoteTool{}, false
}

func composioPick(tools []MCP.RemoteTool, exact string, match func(string) bool) string {
	if _, ok := composioLookup(tools, exact); ok {
		return exact
	}
	for _, t := range tools {
		if match(strings.ToUpper(t.Name)) {
			return t.Name
		}
	}
	return exact
}

func composioGmailThreadSlug(tools []MCP.RemoteTool) string {
	const exact = "GMAIL_FETCH_MESSAGE_BY_THREAD_ID"
	if _, ok := composioLookup(tools, exact); ok {
		return exact
	}
	for _, t := range tools {
		n := strings.ToUpper(t.Name)
		if strings.Contains(n, "GMAIL") && strings.Contains(n, "THREAD") &&
			(strings.Contains(n, "FETCH") || strings.Contains(n, "GET") || strings.Contains(n, "BY")) {
			return t.Name
		}
	}
	for _, t := range tools {
		n := strings.ToUpper(t.Name)
		if strings.Contains(n, "GMAIL") && strings.Contains(n, "MESSAGE") &&
			(strings.Contains(n, "FETCH") || strings.Contains(n, "GET")) && strings.Contains(n, "BY") {
			return t.Name
		}
	}
	return exact
}

func composioCalendarSlug(tools []MCP.RemoteTool) string {
	const fallback = "GOOGLECALENDAR_EVENTS_LIST"
	best := ""
	score := -1
	for _, t := range tools {
		n := strings.ToUpper(t.Name)
		if !strings.Contains(n, "CALENDAR") || (!strings.Contains(n, "EVENT") && !strings.Contains(n, "LIST")) {
			continue
		}
		if strings.Contains(n, "CREATE") || strings.Contains(n, "UPDATE") || strings.Contains(n, "PATCH") ||
			strings.Contains(n, "DELETE") || strings.Contains(n, "MOVE") || strings.Contains(n, "IMPORT") ||
			strings.Contains(n, "INSTANCES") || strings.Contains(n, "FREE") || strings.Contains(n, "FIND") ||
			strings.Contains(n, "GET") || strings.Contains(n, "LIST_CALENDARS") || strings.Contains(n, "CALENDARS_LIST") {
			continue
		}
		s := 0
		if strings.Contains(n, "EVENT") {
			s += 2
		}
		if strings.Contains(n, "LIST") {
			s += 2
		}
		if strings.Contains(n, "EVENTS_LIST") {
			s += 4
		}
		if strings.Contains(n, "ALL_CALENDARS") {
			s--
		}
		if s > score {
			score, best = s, t.Name
		}
	}
	if best == "" {
		return fallback
	}
	return best
}

func composioProfileSlug(tools []MCP.RemoteTool) string {
	if _, ok := composioLookup(tools, "GMAIL_GET_PROFILE"); ok {
		return "GMAIL_GET_PROFILE"
	}
	for _, t := range tools {
		n := strings.ToUpper(t.Name)
		if strings.Contains(n, "GMAIL") && strings.Contains(n, "PROFILE") {
			return t.Name
		}
	}
	return ""
}

func composioAccountEmail(ctx context.Context, client *MCP.Composio, tools []MCP.RemoteTool) string {
	slug := composioProfileSlug(tools)
	if slug == "" {
		return ""
	}
	tool, _ := composioLookup(tools, slug)
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	raw, err := composioCall(ctx, client, slug, composioProfileArgs(tool))
	if err != nil {
		return ""
	}
	obj, _ := composioDecode(raw).(map[string]any)
	if obj == nil {
		return ""
	}
	email := composioString(obj, "emailAddress", "email_address", "email")
	if a, err := mail.ParseAddress(email); err == nil {
		return a.Address
	}
	return ""
}

func composioSchema(tool MCP.RemoteTool) map[string]string {
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if len(tool.InputSchema) == 0 || json.Unmarshal(tool.InputSchema, &schema) != nil {
		return nil
	}
	props := make(map[string]string, len(schema.Properties))
	for k := range schema.Properties {
		props[composioKey(k)] = k
	}
	return props
}

func composioKey(s string) string {
	return strings.NewReplacer("_", "", "-", "", " ", "").Replace(strings.ToLower(s))
}

func composioArg(tool MCP.RemoteTool, names ...string) string {
	props := composioSchema(tool)
	if len(props) == 0 {
		return ""
	}
	for _, name := range names {
		if actual, ok := props[composioKey(name)]; ok {
			return actual
		}
	}
	return ""
}

func composioSearchArgs(tool MCP.RemoteTool, query string, limit int) map[string]any {
	if len(composioSchema(tool)) == 0 {
		return map[string]any{"query": query, "max_results": limit, "verbose": false, "include_payload": false}
	}
	args := map[string]any{}
	queryKey := composioArg(tool, "query", "q")
	if queryKey == "" {
		queryKey = "query"
	}
	args[queryKey] = query
	maxKey := composioArg(tool, "max_results", "maxResults", "limit", "pageSize")
	if maxKey == "" {
		maxKey = "max_results"
	}
	args[maxKey] = limit
	if k := composioArg(tool, "verbose"); k != "" {
		args[k] = false
	}
	if k := composioArg(tool, "include_payload", "includePayload"); k != "" {
		args[k] = false
	}
	if k := composioArg(tool, "user_id", "userId"); k != "" {
		args[k] = "me"
	}
	return args
}

func composioThreadArgs(tool MCP.RemoteTool, id string) map[string]any {
	if len(composioSchema(tool)) == 0 {
		return map[string]any{"thread_id": id}
	}
	args := map[string]any{}
	idKey := composioArg(tool, "thread_id", "threadId", "id", "message_id", "messageId")
	if idKey == "" {
		idKey = "thread_id"
	}
	args[idKey] = id
	if actual := composioArg(tool, "user_id", "userId"); actual != "" {
		args[actual] = "me"
	}
	if actual := composioArg(tool, "format"); actual != "" {
		args[actual] = "metadata"
	}
	return args
}

func composioProfileArgs(tool MCP.RemoteTool) map[string]any {
	if actual := composioArg(tool, "user_id", "userId"); actual != "" {
		return map[string]any{actual: "me"}
	}
	return map[string]any{}
}

func composioCalendarArgs(tool MCP.RemoteTool, desired map[string]any) map[string]any {
	if len(composioSchema(tool)) == 0 {
		return desired
	}
	args := map[string]any{}
	for name, value := range desired {
		actual := composioArg(tool, name)
		if actual == "" {
			switch name {
			case "calendarId", "timeMin", "timeMax", "maxResults":
				actual = name
			default:
				continue
			}
		}
		args[actual] = value
	}
	return args
}

func intArg(v any, fallback int) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return int(n)
		}
	}
	return fallback
}

// composioDecode unwraps the common Composio envelope shapes: a nested data
// object, a JSON-encoded string, or a response_data/result wrapper.
func composioDecode(raw string) any {
	var v any
	if json.Unmarshal([]byte(raw), &v) != nil {
		return nil
	}
	for depth := 0; depth < 3; depth++ {
		switch t := v.(type) {
		case string:
			var next any
			if json.Unmarshal([]byte(t), &next) != nil {
				return v
			}
			v = next
		case map[string]any:
			if composioHasAny(t, "messages", "items", "events", "emails", "results") {
				return v
			}
			found := false
			for _, key := range []string{"data", "response_data", "result", "response"} {
				if next, ok := t[key]; ok {
					switch next.(type) {
					case map[string]any, []any, string:
						v, found = next, true
					}
					if found {
						break
					}
				}
			}
			if !found {
				return v
			}
		default:
			return v
		}
	}
	return v
}

func composioHasAny(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		if _, ok := m[k]; ok {
			return true
		}
	}
	return false
}

func composioObjects(items []any) []map[string]any {
	var out []map[string]any
	for _, item := range items {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func composioMessages(v any) []message {
	var raw []map[string]any
	switch t := v.(type) {
	case []any:
		raw = composioObjects(t)
	case map[string]any:
		for _, key := range []string{"messages", "items", "emails", "results"} {
			if arr, ok := t[key].([]any); ok {
				raw = composioObjects(arr)
				break
			}
			if nested, ok := t[key].(map[string]any); ok {
				if arr, ok := nested["messages"].([]any); ok {
					raw = composioObjects(arr)
					break
				}
			}
		}
		if raw == nil {
			if nested, ok := t["thread"].(map[string]any); ok {
				if arr, ok := nested["messages"].([]any); ok {
					raw = composioObjects(arr)
				}
			}
		}
		if raw == nil {
			if _, ok := t["id"]; ok {
				raw = []map[string]any{t}
			} else if _, ok := t["messageId"]; ok {
				raw = []map[string]any{t}
			}
		}
	}
	out := make([]message, 0, len(raw))
	for _, m := range raw {
		out = append(out, composioMessage(m))
	}
	return out
}

func composioMessage(m map[string]any) message {
	msg := message{
		ID:           composioString(m, "messageId", "message_id", "id"),
		ThreadID:     composioString(m, "threadId", "thread_id", "thread"),
		Snippet:      composioString(m, "snippet", "preview", "message_snippet", "messageSnippet"),
		LabelIDs:     composioStrings(m, "labelIds", "label_ids", "labels"),
		InternalDate: json.Number(composioDate(m)),
		Payload: struct {
			Headers []struct{ Name, Value string }
		}{Headers: composioHeaders(m)},
	}
	if msg.ThreadID == "" {
		msg.ThreadID = msg.ID
	}
	if msg.InternalDate == "" {
		msg.InternalDate = "0"
	}
	return msg
}

func composioString(m map[string]any, keys ...string) string {
	for _, key := range keys {
		switch v := m[key].(type) {
		case string:
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		case json.Number:
			return v.String()
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64)
		case map[string]any:
			for _, nested := range []string{"email", "address", "emailAddress", "email_address", "value", "name"} {
				if s, ok := v[nested].(string); ok && strings.TrimSpace(s) != "" {
					return strings.TrimSpace(s)
				}
			}
		}
	}
	return ""
}

func composioStrings(m map[string]any, keys ...string) []string {
	for _, key := range keys {
		switch v := m[key].(type) {
		case []any:
			var out []string
			for _, item := range v {
				if s, ok := item.(string); ok && s != "" {
					out = append(out, s)
				}
			}
			if len(out) > 0 {
				return out
			}
		case []string:
			if len(v) > 0 {
				return v
			}
		case string:
			if v != "" {
				return strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' })
			}
		}
	}
	return nil
}

func composioDate(m map[string]any) string {
	for _, key := range []string{"internalDate", "internal_date", "messageTimestamp", "message_timestamp", "timestamp", "date", "receivedAt", "received_at"} {
		if ms := composioMillis(m[key]); ms != "" {
			return ms
		}
	}
	if payload, ok := m["payload"].(map[string]any); ok {
		for _, key := range []string{"internalDate", "internal_date", "messageTimestamp", "message_timestamp"} {
			if ms := composioMillis(payload[key]); ms != "" {
				return ms
			}
		}
	}
	return ""
}

func composioMillis(v any) string {
	switch x := v.(type) {
	case json.Number:
		return composioNumericMillis(x.String())
	case float64:
		return composioNumericMillis(strconv.FormatFloat(x, 'f', -1, 64))
	case int64:
		return composioNumericMillis(strconv.FormatInt(x, 10))
	case int:
		return composioNumericMillis(strconv.Itoa(x))
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return ""
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return composioNumericMillis(strconv.FormatInt(n, 10))
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return composioNumericMillis(strconv.FormatInt(int64(f), 10))
		}
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, time.RFC1123Z, time.RFC1123, time.RFC822Z, time.RFC822} {
			if t, err := time.Parse(layout, s); err == nil {
				return strconv.FormatInt(t.UnixMilli(), 10)
			}
		}
	}
	return ""
}

func composioNumericMillis(s string) string {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return ""
	}
	if n < 1_000_000_000_000 {
		n *= 1000
	}
	return strconv.FormatInt(n, 10)
}

func composioHeaders(m map[string]any) []struct{ Name, Value string } {
	var out []struct{ Name, Value string }
	add := func(name, value string) {
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if name == "" || value == "" {
			return
		}
		for _, h := range out {
			if strings.EqualFold(h.Name, name) {
				return
			}
		}
		out = append(out, struct{ Name, Value string }{Name: name, Value: value})
	}
	addHeaders := func(v any) {
		switch list := v.(type) {
		case []any:
			for _, item := range list {
				h, ok := item.(map[string]any)
				if !ok {
					continue
				}
				add(composioString(h, "name", "Name", "header", "key"), composioString(h, "value", "Value"))
			}
		}
	}
	if payload, ok := m["payload"].(map[string]any); ok {
		addHeaders(payload["headers"])
	}
	addHeaders(m["headers"])
	add("From", composioString(m, "from", "sender", "senderEmail", "sender_email"))
	add("Subject", composioString(m, "subject", "subjectLine", "subject_line"))
	add("List-Unsubscribe", composioString(m, "listUnsubscribe", "list_unsubscribe"))
	add("Auto-Submitted", composioString(m, "autoSubmitted", "auto_submitted"))
	add("Precedence", composioString(m, "precedence"))
	add("To", composioString(m, "to", "recipient"))
	return out
}

func messageMillis(m message) string {
	s := m.InternalDate.String()
	if s == "" || s == "0" {
		return ""
	}
	return s
}

func composioMergeThread(msgs, cached []message) []message {
	out := make([]message, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, composioMergeMessage(m, cached))
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, _ := strconv.ParseInt(messageMillis(out[i]), 10, 64)
		b, _ := strconv.ParseInt(messageMillis(out[j]), 10, 64)
		return a < b
	})
	return out
}

func composioMergeMessage(m message, cached []message) message {
	var c *message
	for i := range cached {
		if m.ID != "" && cached[i].ID == m.ID {
			c = &cached[i]
			break
		}
	}
	if c == nil && len(cached) == 1 {
		c = &cached[0]
	}
	if c == nil {
		for i := range cached {
			if m.ThreadID != "" && cached[i].ThreadID == m.ThreadID {
				c = &cached[i]
				break
			}
		}
	}
	if c == nil {
		return m
	}
	if m.ID == "" {
		m.ID = c.ID
	}
	if m.ThreadID == "" {
		m.ThreadID = c.ThreadID
	}
	if m.Snippet == "" {
		m.Snippet = c.Snippet
	}
	if len(m.LabelIDs) == 0 {
		m.LabelIDs = c.LabelIDs
	}
	if messageMillis(m) == "" {
		m.InternalDate = c.InternalDate
	}
	for _, h := range c.Payload.Headers {
		found := false
		for _, existing := range m.Payload.Headers {
			if strings.EqualFold(existing.Name, h.Name) {
				found = true
				break
			}
		}
		if !found {
			m.Payload.Headers = append(m.Payload.Headers, h)
		}
	}
	return m
}

func composioEvents(v any) []event {
	var raw []map[string]any
	switch t := v.(type) {
	case []any:
		raw = composioObjects(t)
	case map[string]any:
		for _, key := range []string{"items", "events", "results"} {
			if arr, ok := t[key].([]any); ok {
				raw = composioObjects(arr)
				break
			}
		}
		if raw == nil {
			for _, key := range []string{"items", "events", "results"} {
				if nested, ok := t[key].(map[string]any); ok {
					if arr, ok := nested["items"].([]any); ok {
						raw = composioObjects(arr)
						break
					}
				}
			}
		}
		if raw == nil {
			if _, ok := t["id"]; ok {
				raw = []map[string]any{t}
			} else if _, ok := t["eventId"]; ok {
				raw = []map[string]any{t}
			}
		}
	}
	out := make([]event, 0, len(raw))
	for _, m := range raw {
		out = append(out, composioEvent(m))
	}
	return out
}

func composioEvent(m map[string]any) event {
	e := event{
		ID:       composioString(m, "id", "eventId", "event_id"),
		Summary:  composioString(m, "summary", "title", "name"),
		Status:   strings.ToLower(composioString(m, "status")),
		HTMLLink: composioString(m, "htmlLink", "html_link", "link", "url"),
		Updated:  composioString(m, "updated", "updatedAt", "updated_at"),
		Created:  composioString(m, "created", "createdAt", "created_at"),
		Start:    composioEventTime(m, "start"),
		End:      composioEventTime(m, "end"),
	}
	if arr, ok := m["attendees"].([]any); ok {
		for _, item := range arr {
			a, ok := item.(map[string]any)
			if !ok {
				continue
			}
			e.Attendees = append(e.Attendees, struct {
				Email, DisplayName, ResponseStatus string
				Self                               bool
			}{
				Email:          composioString(a, "email", "emailAddress", "email_address"),
				DisplayName:    composioString(a, "displayName", "display_name", "name"),
				ResponseStatus: composioString(a, "responseStatus", "response_status"),
				Self:           composioBool(a, "self", "isSelf", "is_self"),
			})
		}
	}
	return e
}

func composioEventTime(m map[string]any, key string) eventTime {
	if v, ok := m[key]; ok {
		switch x := v.(type) {
		case map[string]any:
			if dt := composioString(x, "dateTime", "date_time", "datetime", "time"); dt != "" {
				return eventTime{DateTime: composioRFC3339(dt)}
			}
			if d := composioString(x, "date"); d != "" {
				return eventTime{Date: d}
			}
		case string:
			return composioEventTimeString(x)
		}
	}
	if dt := composioString(m, key+"Time", key+"_time", key+"DateTime", key+"_date_time"); dt != "" {
		return eventTime{DateTime: composioRFC3339(dt)}
	}
	if d := composioString(m, key+"Date", key+"_date"); d != "" {
		return eventTime{Date: d}
	}
	return eventTime{}
}

func composioEventTimeString(s string) eventTime {
	s = strings.TrimSpace(s)
	if s == "" {
		return eventTime{}
	}
	if _, err := time.Parse(time.DateOnly, s); err == nil {
		return eventTime{Date: s}
	}
	return eventTime{DateTime: composioRFC3339(s)}
}

func composioRFC3339(s string) string {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format(time.RFC3339)
		}
	}
	return s
}

func composioBool(m map[string]any, keys ...string) bool {
	for _, key := range keys {
		if v, ok := m[key].(bool); ok {
			return v
		}
	}
	return false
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
func (s *Service) composioClient(ctx context.Context, toolkit string) *MCP.Composio {
	if s.mcp == nil {
		return nil
	}
	client := s.mcp.Composio()
	if client == nil {
		return nil
	}
	ok, err := client.Connected(ctx, toolkit)
	if err != nil || !ok {
		return nil
	}
	return client
}

func (s *Service) external(server string) collector {
	return func(ctx context.Context, w window) ([]Fact, error) {
		// Composio's per-toolkit rows are not native manager connections, so
		// they need their own read path even when mcp_connections is empty.
		if client := s.composioClient(ctx, server); client != nil {
			return s.externalComposio(ctx, client, server, w)
		}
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

func (s *Service) externalComposio(ctx context.Context, client *MCP.Composio, server string, w window) ([]Fact, error) {
	tools := client.Tools(ctx)
	c := connection{id: "composio"}
	if server == "gmail" {
		c.email = composioAccountEmail(ctx, client, tools)
	}
	limit := maxEmails
	if server == "google-calendar" {
		limit = maxEvents
	}
	read := composioReader(client, server, tools)
	if server == "gmail" {
		return s.mail(ctx, c, read, w, &limit)
	}
	return calendar(ctx, c, read, w, &limit)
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
