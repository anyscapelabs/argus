package Responsibility

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/anyscapelabs/argus/Services/MCP"
	"github.com/anyscapelabs/argus/Services/Shared"
)

const (
	composioGmailTrigger   = "GMAIL_NEW_GMAIL_MESSAGE"
	composioSinceKey       = "composio.events_since"
	composioPollInterval   = 60 * time.Second
	composioEventsPageSize = 100
)

// SetComposioProvider wires the router-backed Composio event source. The
// provider is called on every poll because the connector is created during
// bootstrap, after this service is constructed.
func (s *Service) SetComposioProvider(provider func() *MCP.Composio) {
	s.composio = provider
}

type composioSub struct{ trigger, goal, agent, connection string }

// pollComposioGmail drains trigger events delivered by the router. Google is
// Composio-only, so this replaces the native Gmail history poll: no provider
// token ever reaches the device.
func (s *Service) pollComposioGmail(parent context.Context) (bool, error) {
	if s.composio == nil || s.composio() == nil {
		return false, nil
	}
	subs, err := s.composioSubscriptions()
	if err != nil {
		return false, err
	}
	if len(subs) == 0 {
		return false, nil
	}
	client := s.composio()
	s.ensureComposioTrigger(parent, client)

	since := s.composioCursor()
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	events, err := client.Events(ctx, since)
	if err != nil {
		return true, err
	}
	var failures []error
	latest := since
	for _, event := range events {
		if event.CreatedAtMs > latest {
			latest = event.CreatedAtMs
		}
		if !strings.EqualFold(event.TriggerSlug, composioGmailTrigger) {
			continue
		}
		fields := composioGmailFields(event.Payload)
		if fields["id"] == "" {
			fields["id"] = event.ID
		}
		for _, sub := range subs {
			p := map[string]string{
				"id": fields["id"], "thread_id": fields["thread_id"], "from": fields["from"],
				"connection_id": sub.connection, "agent_id": sub.agent,
				"responsibility_id": sub.goal, "trigger_id": sub.trigger,
			}
			if e := s.match(Shared.EventGmailEmailReceived, p); e != nil {
				failures = append(failures, e)
			}
		}
	}
	if latest > since {
		if e := s.db().SetAppSetting(composioSinceKey, strconv.FormatInt(latest, 10)); e != nil {
			failures = append(failures, e)
		}
	}
	return true, errors.Join(failures...)
}

func (s *Service) composioSubscriptions() ([]composioSub, error) {
	// Mirror pollGmail's join exactly: only a bound, connected Gmail connection
	// may receive mail, and an explicit connection filter must match it. This
	// keeps the Composio path and the native path semantically identical.
	rows, err := s.db().SQL().Query(`SELECT t.id,r.id,r.agent_id,m.id
		FROM responsibility_triggers t
		JOIN responsibilities r ON r.id=t.responsibility_id
		JOIN agent_connections b ON b.agent_id=r.agent_id
		JOIN mcp_connections m ON m.id=b.connection_id
		WHERE t.active AND t.event='gmail.email_received' AND r.status IN ('active','waiting')
		AND m.server_id='gmail' AND m.status='connected'
		AND (coalesce(json_extract(t.filter_json,'$.connection_id'),'')='' OR json_extract(t.filter_json,'$.connection_id')=m.id)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var subs []composioSub
	for rows.Next() {
		var sub composioSub
		if err := rows.Scan(&sub.trigger, &sub.goal, &sub.agent, &sub.connection); err != nil {
			return nil, err
		}
		subs = append(subs, sub)
	}
	return subs, rows.Err()
}

func (s *Service) composioCursor() int64 {
	if value, ok, _ := s.db().GetAppSetting(composioSinceKey); ok {
		if since, err := strconv.ParseInt(value, 10, 64); err == nil {
			return since
		}
	}
	// First run: start from now so pre-existing mail is not replayed.
	now := s.now().UnixMilli()
	_ = s.db().SetAppSetting(composioSinceKey, strconv.FormatInt(now, 10))
	return now
}

// ensureComposioTrigger activates GMAIL_NEW_GMAIL_MESSAGE once per account.
// Upsert is idempotent, so a concurrent call is harmless; failures are logged
// and retried on the next poll.
func (s *Service) ensureComposioTrigger(ctx context.Context, client *MCP.Composio) {
	if value, ok, _ := s.db().GetAppSetting("composio.gmail_trigger"); ok && value != "" {
		return
	}
	call, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	id, err := client.UpsertTrigger(call, composioGmailTrigger, "")
	if err != nil {
		log.Printf("responsibility: Composio Gmail trigger unavailable: %v", err)
		return
	}
	if id != "" {
		_ = s.db().SetAppSetting("composio.gmail_trigger", id)
	}
}

func composioGmailFields(raw json.RawMessage) map[string]string {
	var envelope struct {
		Data map[string]any `json:"data"`
	}
	_ = json.Unmarshal(raw, &envelope)
	data := envelope.Data
	if data == nil {
		var direct map[string]any
		if json.Unmarshal(raw, &direct) == nil {
			data = direct
		}
	}
	pick := func(keys ...string) string {
		for _, key := range keys {
			if value, ok := data[key]; ok {
				if text, ok := value.(string); ok && text != "" {
					return text
				}
			}
		}
		return ""
	}
	return map[string]string{
		"id":        pick("id", "message_id", "messageId"),
		"thread_id": pick("thread_id", "threadId"),
		"from":      pick("sender", "from", "sender_email", "senderEmail"),
	}
}
