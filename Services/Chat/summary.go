package Chat

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/anyscapelabs/argus/Protocol"
	"github.com/anyscapelabs/argus/Storage"
)

const (
	// summaryKeepRecent is how many of the newest messages are never folded
	// into the summary; they stay in the replayed window verbatim.
	summaryKeepRecent = 40
	// summaryMinNew is the least number of new rows worth a model call.
	summaryMinNew = 12
	// summaryMinTokens is the least amount of new text worth a model call.
	summaryMinTokens = 3000
	// summaryMaxTokens bounds the generated summary.
	summaryMaxTokens = 600
	// summaryPromptChars bounds the transcript handed to the summarizer.
	summaryPromptChars = 12000
)

const summarySystemPrompt = "You maintain a compact, factual memory of an ongoing conversation. " +
	"Preserve decisions, facts, preferences, names, IDs, file paths, errors, and open tasks. " +
	"Never invent details. Reply with plain text under 400 words."

// summaryMu serializes summary generation. tryLock means a busy summarizer
// never queues another call behind it: the next turn will catch up.
var summaryMu sync.Mutex

// loadSummary reads the persisted rolling summary, best-effort. Any storage
// problem is treated as "no summary" so a turn never fails on it.
func (s *Service) loadSummary(agentID, threadID string) (Storage.ConversationSummary, bool) {
	if s == nil || s.Core == nil || s.Core.DB == nil {
		return Storage.ConversationSummary{}, false
	}
	sum, found, err := Storage.GetConversationSummary(s.Core.DB.SQL(), agentID, threadID)
	if err != nil {
		return Storage.ConversationSummary{}, false
	}
	return sum, found
}

// maybeSummarize folds the messages between the last covered seq and cutoff into
// the rolling summary. It returns silently whenever there is too little new
// material; the model call is best-effort and a deterministic fallback keeps the
// summary useful even when it fails.
func (s *Service) maybeSummarize(ctx context.Context, agentID, threadID string, throughSeq int) {
	if s == nil || s.Core == nil || s.Core.DB == nil || throughSeq <= 0 {
		return
	}
	if !summaryMu.TryLock() {
		return
	}
	defer summaryMu.Unlock()

	previous, hasPrevious := s.loadSummary(agentID, threadID)
	from := 0
	if hasPrevious {
		from = previous.CoveredSeq
	}
	cutoff := throughSeq - summaryKeepRecent
	if cutoff <= from {
		return
	}
	limit := cutoff - from
	if limit <= 0 {
		return
	}
	rows, err := s.Core.DB.ListMessageRange(agentID, from+1, cutoff, limit)
	if err != nil || len(rows) < summaryMinNew {
		return
	}
	total := 0
	for _, m := range rows {
		total += Storage.EstimateTextTokens(summaryRowText(m))
	}
	if total < summaryMinTokens {
		return
	}

	transcript := summaryTranscript(rows, previous.Text, previous.CoveredSeq)
	prompt := "Update the rolling memory of this conversation. " +
		"Merge the previous summary (if present) with the new messages into one compact record; " +
		"do not repeat what is already captured and do not invent anything.\n\n" + transcript

	text := ""
	callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	if out, cerr := s.Complete(callCtx, summarySystemPrompt, prompt, summaryMaxTokens); cerr == nil {
		text = strings.TrimSpace(out)
	}
	cancel()
	if text == "" {
		text = fallbackSummary(rows)
	}
	if text == "" {
		return
	}

	_ = Storage.UpsertConversationSummary(s.Core.DB, Storage.ConversationSummary{
		AgentID:    agentID,
		ThreadID:   threadID,
		CoveredSeq: cutoff,
		Text:       text,
		Tokens:     Storage.EstimateTextTokens(text),
		UpdatedAt:  time.Now().UnixMilli(),
	})
}

// kickSummary runs maybeSummarize off the send path so a turn never waits on it.
func (s *Service) kickSummary(agentID, threadID string, throughSeq int) {
	if s == nil || s.Core == nil || s.Core.DB == nil {
		return
	}
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("chat: conversation summary panic: %v", r)
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		s.maybeSummarize(ctx, agentID, threadID, throughSeq)
	}()
}

// summaryTranscript renders rows with seq markers inside the prompt budget.
// Long text is shortened per block so one huge tool result cannot crowd out
// every other message.
func summaryTranscript(rows []Storage.Message, previous string, previousSeq int) string {
	var b strings.Builder
	if strings.TrimSpace(previous) != "" {
		fmt.Fprintf(&b, "Previous summary (through seq %d):\n%s\n\n", previousSeq, strings.TrimSpace(previous))
	}
	for _, m := range rows {
		text := summaryRowText(m)
		if text == "" {
			continue
		}
		line := fmt.Sprintf("[%d] %s: %s\n", m.Seq, m.Role, text)
		if b.Len()+len(line) > summaryPromptChars {
			break
		}
		b.WriteString(line)
	}
	return strings.TrimSpace(b.String())
}

// summaryRowText flattens a row into one line: user/assistant text is capped at
// 400 chars, tool results at 200, and tool calls become a short name marker.
func summaryRowText(m Storage.Message) string {
	var parts []string
	for _, block := range m.Blocks() {
		switch block.Type {
		case Protocol.BlockText:
			if text := strings.TrimSpace(block.Text); text != "" {
				parts = append(parts, truncateSummaryRunes(text, 400))
			}
		case Protocol.BlockToolResult:
			if text := strings.TrimSpace(block.Text); text != "" {
				parts = append(parts, "[tool result] "+truncateSummaryRunes(text, 200))
			}
		case Protocol.BlockToolUse:
			if block.ToolCall != nil && block.ToolCall.Name != "" {
				parts = append(parts, "[tool use] "+block.ToolCall.Name)
			}
		}
	}
	if len(parts) == 0 {
		if text := strings.TrimSpace(m.Text); text != "" {
			return truncateSummaryRunes(strings.Join(strings.Fields(text), " "), 400)
		}
		return ""
	}
	return strings.Join(parts, " ")
}

// fallbackSummary is the deterministic summary used when the model call fails:
// the last ~20 user messages plus the last assistant message, so a later turn
// still knows what was asked and where things ended.
func fallbackSummary(rows []Storage.Message) string {
	var userLines []string
	for _, m := range rows {
		if m.Role != "user" {
			continue
		}
		text := strings.TrimSpace(m.Text)
		if text == "" {
			text = summaryRowText(m)
		}
		text = strings.Join(strings.Fields(text), " ")
		if text == "" {
			continue
		}
		userLines = append(userLines, fmt.Sprintf("- [%d] user: %s", m.Seq, truncateSummaryRunes(text, 400)))
	}
	if len(userLines) > 20 {
		userLines = userLines[len(userLines)-20:]
	}
	var b strings.Builder
	for _, line := range userLines {
		b.WriteString(line)
		b.WriteString("\n")
	}
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Role != "assistant" {
			continue
		}
		text := strings.TrimSpace(rows[i].Text)
		if text == "" {
			text = summaryRowText(rows[i])
		}
		text = strings.Join(strings.Fields(text), " ")
		if text != "" {
			fmt.Fprintf(&b, "- [%d] assistant: %s\n", rows[i].Seq, truncateSummaryRunes(text, 400))
		}
		break
	}
	if strings.TrimSpace(b.String()) == "" && len(rows) > 0 {
		last := rows[len(rows)-1]
		fmt.Fprintf(&b, "- [%d] %s: %s\n", last.Seq, last.Role, truncateSummaryRunes(summaryRowText(last), 400))
	}
	return strings.TrimSpace(b.String())
}

func truncateSummaryRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	rs := []rune(s)
	if len(rs) <= max {
		return s
	}
	return string(rs[:max]) + "…"
}
