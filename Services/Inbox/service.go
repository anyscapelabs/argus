// Package Inbox is the zero-inbox agent. It reads only message metadata, sorts
// obvious spam and promotions, labels what matters, and drafts replies for the
// user to send. It never sends and never makes a judgement call for the user:
// ambiguous mail is left alone. Every change is proposed first and reversible.
package Inbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync/atomic"
	"time"

	"github.com/anyscapelabs/argus/Services/MCP"
	"github.com/anyscapelabs/argus/Services/Proactive"
	"github.com/anyscapelabs/argus/Services/Shared"
	"github.com/anyscapelabs/argus/Storage"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	enabledKey    = "inbox.enabled"
	autoKey       = "inbox.auto"
	inboxAgent    = "default"
	inboxInterval = 30 * time.Minute
	maxMessages   = 25
)

type Service struct {
	Core      *Shared.Core
	Proactive *Proactive.Service
	Composio  func() *MCP.Composio

	cancel  context.CancelFunc
	running atomic.Bool
}

func New(core *Shared.Core, proactive *Proactive.Service, composio func() *MCP.Composio) *Service {
	s := &Service{Core: core, Proactive: proactive, Composio: composio}
	if proactive != nil {
		proactive.Register("inbox_archive", Proactive.Applier{Apply: s.applyArchive, Undo: s.undoArchive})
		proactive.Register("inbox_trash", Proactive.Applier{Apply: s.applyTrash, Undo: s.undoTrash})
		proactive.Register("inbox_label", Proactive.Applier{Apply: s.applyLabel, Undo: s.undoLabel})
		proactive.Register("inbox_draft", Proactive.Applier{Apply: s.applyDraft})
	}
	return s
}

func (s *Service) flag(key string) bool {
	if s.Core == nil || s.Core.DB == nil {
		return false
	}
	v, found, err := s.Core.DB.GetAppSetting(key)
	return err == nil && found && v == "true"
}

func (s *Service) Start(ctx context.Context) {
	if s == nil || s.Core == nil || s.Core.DB == nil {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	go func() {
		timer := time.NewTimer(3 * time.Minute)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				if s.flag(enabledKey) && s.running.CompareAndSwap(false, true) {
					if err := s.RunOnce(ctx); err != nil {
						log.Printf("inbox: triage failed: %v", err)
					}
					s.running.Store(false)
				}
				timer.Reset(inboxInterval)
			}
		}
	}()
}

func (s *Service) Stop() {
	if s.cancel != nil {
		s.cancel()
	}
}

func (s *Service) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	if err := s.Core.Bootstrap(ctx); err != nil {
		return err
	}
	s.Core.OnEvent(func(name string, data any) {
		if name != Shared.EventSettingsChanged {
			return
		}
		m, ok := data.(map[string]string)
		if !ok || m["key"] != enabledKey || m["value"] != "true" {
			return
		}
		s.scheduleImmediateRun()
	})
	s.Start(context.Background())
	return nil
}

// CheckNow runs one triage pass on demand, under a bounded context. It refuses
// to overlap a pass already in flight rather than queueing another one.
func (s *Service) CheckNow() Shared.ActionResult {
	if s == nil || s.Core == nil || s.Core.DB == nil {
		return Shared.ActionResult{Error: Shared.NewError(Shared.CodeNotConfigured, "The agent is still starting")}
	}
	if !s.running.CompareAndSwap(false, true) {
		return Shared.ActionResult{Error: Shared.NewError(Shared.CodeBusy, "Inbox triage is already running")}
	}
	defer s.running.Store(false)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := s.RunOnce(ctx); err != nil {
		return Shared.ActionResult{Error: Shared.NewError(Shared.CodeProviderError, err.Error())}
	}
	return Shared.ActionResult{Ok: true}
}

// scheduleImmediateRun debounces a settings change into a single pass so a
// burst of saves does not stack runs. It re-checks the flag after the delay
// and yields to any pass that started in the meantime.
func (s *Service) scheduleImmediateRun() {
	go func() {
		time.Sleep(500 * time.Millisecond)
		if !s.flag(enabledKey) {
			return
		}
		if !s.running.CompareAndSwap(false, true) {
			return
		}
		defer s.running.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := s.RunOnce(ctx); err != nil {
			log.Printf("inbox: triage failed: %v", err)
		}
	}()
}

func (s *Service) ServiceShutdown() error { s.Stop(); return nil }

type message struct {
	ID      string
	Thread  string
	Subject string
	From    string
	Labels  []string
	Snippet string
}

func (s *Service) client() *MCP.Composio {
	if s == nil || s.Composio == nil {
		return nil
	}
	return s.Composio()
}

// RunOnce fetches recent unread mail metadata and proposes triage. It is
// exported so the tray "check now" and tests can drive it.
func (s *Service) RunOnce(ctx context.Context) error {
	client := s.client()
	if client == nil {
		return errors.New("inbox: Composio is not configured")
	}
	raw, err := client.CallTool(ctx, "GMAIL_FETCH_EMAILS", `{"query":"is:unread newer_than:2d -in:sent","max_results":25,"verbose":false,"include_payload":false}`)
	if err != nil {
		return err
	}
	msgs := parseMessages(raw)
	proposed := 0
	for _, m := range msgs {
		if proposed >= maxMessages || ctx.Err() != nil {
			break
		}
		if m.ID == "" {
			continue
		}
		kind, label, _, confidence := s.classify(ctx, m)
		switch kind {
		case "trash":
			if s.seen(m.ID, "trash") {
				continue
			}
			if _, err := s.propose(ctx, m, "inbox_trash", "Trash obvious spam: "+m.Subject,
				"From "+m.From+". Trash is recoverable and can be undone.", confidence, map[string]any{"message_id": m.ID}); err == nil {
				proposed++
			}
		case "archive":
			if s.seen(m.ID, "archive") {
				continue
			}
			if _, err := s.propose(ctx, m, "inbox_archive", "Archive promotion: "+m.Subject,
				"From "+m.From+". Archived, not deleted; undo restores it to the inbox.", confidence, map[string]any{"message_id": m.ID}); err == nil {
				proposed++
			}
		case "important":
			if !s.seen(m.ID, "label") {
				if _, err := s.propose(ctx, m, "inbox_label", "Label important: "+m.Subject,
					"From "+m.From+". I'll mark it Important and leave the decision to you.", confidence, map[string]any{"message_id": m.ID, "label_id": "IMPORTANT"}); err == nil {
					proposed++
				}
			}
			if label && !s.seen(m.ID, "draft") {
				if _, err := s.proposeDraft(ctx, m, confidence); err == nil {
					proposed++
				}
			}
		}
	}
	return nil
}

func (s *Service) seen(messageID, action string) bool {
	var n int
	_ = s.Core.DB.SQL().QueryRow(`SELECT count(*) FROM observations WHERE agent_id=? AND kind='inbox' AND key=?`, inboxAgent, messageID+":"+action).Scan(&n)
	return n > 0
}

func (s *Service) markSeen(messageID, action string) {
	_ = Storage.UpsertObservation(s.Core.DB.SQL(), inboxAgent, "inbox", messageID+":"+action, messageID+":"+action, time.Now().UnixMilli())
}

func (s *Service) propose(ctx context.Context, m message, kind, title, detail string, confidence float64, payload map[string]any) (string, error) {
	if confidence < 0.6 {
		return "", nil
	}
	payload["subject"] = m.Subject
	payload["from"] = m.From
	raw, _ := json.Marshal(payload)
	id, err := s.Proactive.Propose(ctx, Storage.ProactiveAction{
		AgentID: inboxAgent, Kind: kind, Title: title, Detail: detail,
		PayloadJSON: raw, Confidence: confidence,
	})
	if err != nil {
		return "", err
	}
	action := strings.TrimPrefix(kind, "inbox_")
	s.markSeen(m.ID, action)
	if s.flag(autoKey) {
		if _, err := s.Proactive.Approve(ctx, id); err != nil {
			log.Printf("inbox: auto-apply %s failed: %v", id, err)
		}
	}
	return id, nil
}

func (s *Service) proposeDraft(ctx context.Context, m message, confidence float64) (string, error) {
	body := fmt.Sprintf("Hi,\n\nThanks for your message about \"%s\".\n\n%s\n\nBest,\n", truncate(m.Subject, 100), truncate(m.Snippet, 400))
	payload, _ := json.Marshal(map[string]any{
		"message_id": m.ID, "to": senderAddress(m.From), "subject": replySubject(m.Subject), "body": body,
	})
	id, err := s.Proactive.Propose(ctx, Storage.ProactiveAction{
		AgentID: inboxAgent, Kind: "inbox_draft",
		Title:       "Draft a reply: " + m.Subject,
		Detail:      "A draft reply for you to review and send. Nothing is sent automatically.",
		PayloadJSON: payload, Confidence: confidence,
	})
	if err != nil {
		return "", err
	}
	s.markSeen(m.ID, "draft")
	if s.flag(autoKey) {
		// Even in auto mode a draft is inert; it is only created in Gmail.
		if _, err := s.Proactive.Approve(ctx, id); err != nil {
			log.Printf("inbox: auto-draft %s failed: %v", id, err)
		}
	}
	return id, nil
}

// classify returns one of trash/archive/important/none. Rules run first so a
// model outage degrades to deterministic behaviour rather than no triage.
func (s *Service) classify(ctx context.Context, m message) (kind string, draft bool, title string, confidence float64) {
	labels := strings.Join(m.Labels, " ")
	low := strings.ToLower(m.From + " " + m.Subject + " " + m.Snippet)
	switch {
	case strings.Contains(labels, "SPAM"):
		return "trash", false, "spam", 0.95
	case strings.Contains(labels, "CATEGORY_PROMOTIONS"), strings.Contains(low, "unsubscribe"), strings.Contains(low, "newsletter"), strings.Contains(low, "% off"), strings.Contains(low, "sale ends"):
		return "archive", false, "promotion", 0.85
	case bulkSender(m.From):
		return "archive", false, "bulk", 0.7
	}
	important := containsAny(low, []string{"invoice", "meeting", "interview", "urgent", "action required", "deadline", "proposal", "contract", "payment", "question"})
	if important {
		return "important", strings.Contains(low, "?") || strings.Contains(low, "question"), "important", 0.8
	}
	// Let the small model name the ambiguous middle, but only to decide between
	// "important" and "leave it". It never authorizes a destructive action.
	if s.Proactive != nil && s.Proactive.Chat != nil {
		out, err := s.Proactive.Decide(ctx,
			"Classify one email as IMPORTANT or IGNORE. IMPORTANT means a human likely needs to act. Reply with one word.",
			"From: "+m.From+"\nSubject: "+m.Subject+"\nSnippet: "+truncate(m.Snippet, 300), 8)
		if err == nil && strings.Contains(strings.ToUpper(out), "IMPORTANT") {
			return "important", false, "model", 0.65
		}
	}
	return "none", false, "", 0
}

// --- appliers -------------------------------------------------------------

func (s *Service) call(ctx context.Context, tool string, args map[string]any) error {
	client := s.client()
	if client == nil {
		return errors.New("inbox: Composio is not configured")
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return err
	}
	_, err = client.CallTool(ctx, tool, string(raw))
	return err
}

func (s *Service) applyArchive(ctx context.Context, p Storage.ProactiveAction) (map[string]any, error) {
	var m struct {
		MessageID string `json:"message_id"`
	}
	if err := json.Unmarshal(p.PayloadJSON, &m); err != nil || m.MessageID == "" {
		return nil, errors.New("inbox: invalid archive payload")
	}
	err := s.call(ctx, "GMAIL_BATCH_MODIFY_MESSAGES", map[string]any{"messageIds": []string{m.MessageID}, "removeLabelIds": []string{"INBOX"}})
	return map[string]any{"message_id": m.MessageID}, err
}

func (s *Service) undoArchive(ctx context.Context, p Storage.ProactiveAction) error {
	var m struct {
		MessageID string `json:"message_id"`
	}
	if err := json.Unmarshal(p.PayloadJSON, &m); err != nil || m.MessageID == "" {
		return errors.New("inbox: nothing to undo")
	}
	return s.call(ctx, "GMAIL_BATCH_MODIFY_MESSAGES", map[string]any{"messageIds": []string{m.MessageID}, "addLabelIds": []string{"INBOX"}})
}

func (s *Service) applyTrash(ctx context.Context, p Storage.ProactiveAction) (map[string]any, error) {
	var m struct {
		MessageID string `json:"message_id"`
	}
	if err := json.Unmarshal(p.PayloadJSON, &m); err != nil || m.MessageID == "" {
		return nil, errors.New("inbox: invalid trash payload")
	}
	err := s.call(ctx, "GMAIL_MOVE_TO_TRASH", map[string]any{"message_id": m.MessageID})
	return map[string]any{"message_id": m.MessageID}, err
}

func (s *Service) undoTrash(ctx context.Context, p Storage.ProactiveAction) error {
	var m struct {
		MessageID string `json:"message_id"`
	}
	if err := json.Unmarshal(p.PayloadJSON, &m); err != nil || m.MessageID == "" {
		return errors.New("inbox: nothing to undo")
	}
	return s.call(ctx, "GMAIL_UNTRASH_MESSAGE", map[string]any{"message_id": m.MessageID})
}

func (s *Service) applyLabel(ctx context.Context, p Storage.ProactiveAction) (map[string]any, error) {
	var m struct {
		MessageID string `json:"message_id"`
		LabelID   string `json:"label_id"`
	}
	if err := json.Unmarshal(p.PayloadJSON, &m); err != nil || m.MessageID == "" {
		return nil, errors.New("inbox: invalid label payload")
	}
	if m.LabelID == "" {
		m.LabelID = "IMPORTANT"
	}
	err := s.call(ctx, "GMAIL_BATCH_MODIFY_MESSAGES", map[string]any{"messageIds": []string{m.MessageID}, "addLabelIds": []string{m.LabelID}})
	return map[string]any{"message_id": m.MessageID, "label_id": m.LabelID}, err
}

func (s *Service) undoLabel(ctx context.Context, p Storage.ProactiveAction) error {
	var m struct {
		MessageID string `json:"message_id"`
		LabelID   string `json:"label_id"`
	}
	if err := json.Unmarshal(p.PayloadJSON, &m); err != nil || m.MessageID == "" {
		return errors.New("inbox: nothing to undo")
	}
	if m.LabelID == "" {
		m.LabelID = "IMPORTANT"
	}
	return s.call(ctx, "GMAIL_BATCH_MODIFY_MESSAGES", map[string]any{"messageIds": []string{m.MessageID}, "removeLabelIds": []string{m.LabelID}})
}

func (s *Service) applyDraft(ctx context.Context, p Storage.ProactiveAction) (map[string]any, error) {
	var d struct {
		To      string `json:"to"`
		Subject string `json:"subject"`
		Body    string `json:"body"`
	}
	if err := json.Unmarshal(p.PayloadJSON, &d); err != nil || d.Body == "" {
		return nil, errors.New("inbox: invalid draft payload")
	}
	args := map[string]any{"body": d.Body, "is_html": false}
	if d.To != "" {
		args["to"] = d.To
	}
	if d.Subject != "" {
		args["subject"] = d.Subject
	}
	return nil, s.call(ctx, "GMAIL_CREATE_EMAIL_DRAFT", args)
}

// --- parsing --------------------------------------------------------------

func parseMessages(raw string) []message {
	var data any
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		return nil
	}
	// Composio data is sometimes a JSON string inside data.
	if s, ok := data.(string); ok {
		_ = json.Unmarshal([]byte(s), &data)
	}
	obj, _ := data.(map[string]any)
	if obj == nil {
		return nil
	}
	inner := obj
	if d, ok := obj["data"].(map[string]any); ok {
		inner = d
	}
	arr, _ := inner["messages"].([]any)
	if arr == nil {
		arr, _ = inner["items"].([]any)
	}
	var out []message
	for _, item := range arr {
		m, _ := item.(map[string]any)
		if m == nil {
			continue
		}
		out = append(out, message{
			ID:      str(m, "id", "messageId", "message_id"),
			Thread:  str(m, "threadId", "thread_id", "thread"),
			Subject: str(m, "subject", "subjectLine"),
			From:    str(m, "sender", "from", "senderEmail", "sender_email"),
			Labels:  strs(m, "labelIds", "label_ids", "labels"),
			Snippet: str(m, "snippet", "preview", "message_snippet"),
		})
	}
	return out
}

func str(m map[string]any, keys ...string) string {
	for _, k := range keys {
		switch v := m[k].(type) {
		case string:
			if v != "" {
				return v
			}
		case map[string]any:
			if s, ok := v["email"].(string); ok && s != "" {
				return s
			}
		}
	}
	return ""
}

func strs(m map[string]any, keys ...string) []string {
	for _, k := range keys {
		if arr, ok := m[k].([]any); ok {
			out := make([]string, 0, len(arr))
			for _, v := range arr {
				if s, ok := v.(string); ok {
					out = append(out, s)
				}
			}
			return out
		}
	}
	return nil
}

func senderAddress(from string) string {
	if i := strings.IndexByte(from, '<'); i >= 0 {
		rest := from[i+1:]
		if j := strings.IndexByte(rest, '>'); j >= 0 {
			return strings.TrimSpace(rest[:j])
		}
	}
	return strings.TrimSpace(from)
}

func bulkSender(from string) bool {
	low := strings.ToLower(from)
	for _, w := range []string{"no-reply", "noreply", "donotreply", "notifications@", "news@", "marketing@", "info@"} {
		if strings.Contains(low, w) {
			return true
		}
	}
	return false
}

func replySubject(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "Re:"
	}
	if strings.HasPrefix(strings.ToLower(s), "re:") {
		return s
	}
	return "Re: " + s
}

func containsAny(low string, words []string) bool {
	for _, w := range words {
		if strings.Contains(low, w) {
			return true
		}
	}
	return false
}

func truncate(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
