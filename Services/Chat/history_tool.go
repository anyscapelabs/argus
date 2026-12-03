package Chat

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/anyscapelabs/argus/Protocol"
	"github.com/anyscapelabs/argus/Storage"
)

// How much of a chat is replayed to the model on every send. A model that can
// call tools only needs the last few turns to stay coherent; everything older
// is one conversation_read call away, so a bare "hello" no longer drags tens of
// thousands of tokens of old transcript along. The router only allows models
// that can call tools, so there is no long-replay fallback.
const (
	recentHistoryTokens   = 8000
	recentHistoryMessages = 40
)

const (
	historySearchDefault = 8
	historySearchMax     = 20
	historyReadSpan      = 20
	historyReadMsgChars  = 1500
	historySnippetChars  = 240
	// historySnippetTotal bounds one search result's rendered snippets.
	historySnippetTotal = 6000
	// historyReadTotal bounds one full-message read's rendered text.
	historyReadTotal = 12000
)

var conversationReadToolDef = Protocol.ToolDef{
	Name: "conversation_read",
	Description: "Look up earlier messages of this chat that are no longer in your context. " +
		"Only the latest few turns are replayed to you; everything older stays in the app's storage. Free, no approval. " +
		"Call it ONLY when the user points at something you cannot see (\"as we discussed\", \"that report from Monday\", " +
		"\"continue where we left off\") or a task clearly depends on earlier details. " +
		"Never call it for greetings, self-contained requests, or just to be thorough. " +
		"Pass query (words that appear in the message; every word must match) to find messages — tool output is searchable too. " +
		"Use after_seq / before_seq to narrow the range and include_tool_output=false to skip blocks. " +
		"Then pass from_seq (and optionally to_seq) with a number from a result to read those messages in full.",
	Schema: json.RawMessage(`{
		"type": "object",
		"properties": {
			"query": {
				"type": "string",
				"description": "Words to find in earlier messages; every word must appear. Returns short snippets with message numbers."
			},
			"limit": {
				"type": "integer",
				"description": "Maximum matches to return (default 8, at most 20)"
			},
			"after_seq": {
				"type": "integer",
				"description": "Only matches newer than this message number (exclusive)"
			},
			"before_seq": {
				"type": "integer",
				"description": "Only matches older than this message number (exclusive)"
			},
			"include_tool_output": {
				"type": "boolean",
				"description": "Also search tool calls and results (default true)"
			},
			"from_seq": {
				"type": "integer",
				"description": "First message number to read in full, taken from a search result"
			},
			"to_seq": {
				"type": "integer",
				"description": "Last message number to read (default from_seq + 9; at most 20 messages per call)"
			}
		}
	}`),
}

func (s *Service) runConversationRead(
	agentID string,
	call Protocol.ToolCall,
	result func(text string, isError bool) Protocol.Block,
	activity func(kind, command string),
) Protocol.Block {
	var input struct {
		Query             string `json:"query"`
		Limit             int    `json:"limit"`
		FromSeq           int    `json:"from_seq"`
		ToSeq             int    `json:"to_seq"`
		AfterSeq          int    `json:"after_seq"`
		BeforeSeq         int    `json:"before_seq"`
		IncludeToolOutput *bool  `json:"include_tool_output"`
	}
	if err := json.Unmarshal([]byte(call.Input), &input); err != nil {
		return result("invalid tool input: could not parse the conversation_read arguments", true)
	}
	query := strings.TrimSpace(input.Query)

	if query != "" {
		normalized := normalizeSearchQuery(query)
		limit := input.Limit
		if limit <= 0 {
			limit = historySearchDefault
		}
		if limit > historySearchMax {
			limit = historySearchMax
		}
		includeToolOutput := true
		if input.IncludeToolOutput != nil {
			includeToolOutput = *input.IncludeToolOutput
		}
		activity("tool_started", normalized)
		msgs, err := s.Core.DB.SearchMessagesAdvanced(agentID, normalized, Storage.SearchOptions{
			AfterSeq:          input.AfterSeq,
			BeforeSeq:         input.BeforeSeq,
			Limit:             limit,
			IncludeToolOutput: includeToolOutput,
		})
		activity("tool_finished", normalized)
		if err != nil {
			return result("could not search the conversation: "+err.Error(), true)
		}
		if len(msgs) == 0 {
			return result("No earlier message contains all of: "+normalized+". Try fewer or different words.", false)
		}
		terms := strings.Fields(normalized)
		first := ""
		if len(terms) > 0 {
			first = terms[0]
		}
		header := fmt.Sprintf("%d message(s) match %q, newest first. Read one in full with from_seq.\n", len(msgs), normalized)
		var b strings.Builder
		b.WriteString(header)
		used := len(header)
		shown := 0
		for _, m := range msgs {
			line := conversationSearchLine(m, terms, first)
			if line == "" {
				continue
			}
			if used+len(line) > historySnippetTotal {
				break
			}
			used += len(line)
			b.WriteString(line)
			shown++
		}
		if shown == 0 {
			return result(fmt.Sprintf("Matches for %q were too large to render. Read a specific range with from_seq.", normalized), false)
		}
		return result(b.String(), false)
	}

	if input.FromSeq > 0 {
		from := input.FromSeq
		to := input.ToSeq
		if to < from {
			to = from + 9
		}
		if to-from+1 > historyReadSpan {
			to = from + historyReadSpan - 1
		}
		label := fmt.Sprintf("#%d–#%d", from, to)
		activity("tool_started", label)
		msgs, err := s.Core.DB.ListMessageRange(agentID, from, to, historyReadSpan)
		activity("tool_finished", label)
		if err != nil {
			return result("could not read the conversation: "+err.Error(), true)
		}
		var b strings.Builder
		used := 0
		shown := 0
		for _, m := range msgs {
			text := readMessagePreview(m)
			if text == "" {
				continue
			}
			if utf8.RuneCountInString(text) > historyReadMsgChars {
				text = string([]rune(text)[:historyReadMsgChars]) + " […message truncated]"
			}
			line := fmt.Sprintf("#%d %s %s\n%s\n\n", m.Seq, m.Role, historyStamp(m), text)
			if used+len(line) > historyReadTotal {
				break
			}
			used += len(line)
			b.WriteString(line)
			shown++
		}
		if shown == 0 {
			return result(fmt.Sprintf("No readable messages in %s. Search with query to find real message numbers.", label), false)
		}
		return result(b.String(), false)
	}

	return result("conversation_read needs either query (to find earlier messages) or from_seq (to read them).", true)
}

// normalizeSearchQuery drops filler words that would otherwise force an exact
// phrase match, keeping the original text when nothing meaningful is left.
func normalizeSearchQuery(query string) string {
	q := strings.TrimSpace(query)
	if q == "" {
		return ""
	}
	stop := map[string]bool{
		"the": true, "we": true, "our": true, "that": true,
		"from": true, "where": true, "left": true, "off": true,
	}
	fields := strings.Fields(q)
	kept := make([]string, 0, len(fields))
	for _, field := range fields {
		if stop[strings.ToLower(field)] {
			continue
		}
		kept = append(kept, field)
	}
	if len(kept) == 0 {
		return q
	}
	return strings.ToLower(strings.Join(kept, " "))
}

func conversationSearchLine(m Storage.Message, terms []string, first string) string {
	text := strings.TrimSpace(m.Text)
	if text != "" && containsAnyTerm(text, terms) {
		return fmt.Sprintf("#%d %s %s: %s\n", m.Seq, m.Role, historyStamp(m), snippetAround(text, first, historySnippetChars))
	}
	if preview := blockMatchPreview(m, historySnippetChars); preview != "" {
		return fmt.Sprintf("#%d %s %s: [tool output] %s\n", m.Seq, m.Role, historyStamp(m), preview)
	}
	if text != "" {
		return fmt.Sprintf("#%d %s %s: %s\n", m.Seq, m.Role, historyStamp(m), snippetAround(text, first, historySnippetChars))
	}
	return ""
}

func containsAnyTerm(text string, terms []string) bool {
	hay := strings.ToLower(text)
	for _, term := range terms {
		if strings.Contains(hay, strings.ToLower(term)) {
			return true
		}
	}
	return false
}

// blockMatchPreview renders the first non-empty block of a row as a short,
// human-readable preview. It never emits raw tool JSON.
func blockMatchPreview(m Storage.Message, max int) string {
	for _, block := range m.Blocks() {
		switch block.Type {
		case Protocol.BlockToolResult:
			if text := strings.TrimSpace(block.Text); text != "" {
				return truncateSummaryRunes(strings.Join(strings.Fields(text), " "), max)
			}
		case Protocol.BlockText:
			if text := strings.TrimSpace(block.Text); text != "" {
				return truncateSummaryRunes(strings.Join(strings.Fields(text), " "), max)
			}
		case Protocol.BlockToolUse:
			if block.ToolCall != nil && block.ToolCall.Name != "" {
				return "[tool use] " + block.ToolCall.Name
			}
		}
	}
	return ""
}

// readMessagePreview shows a row's text, or a compact block preview when the
// row only carries tool round-trip data.
func readMessagePreview(m Storage.Message) string {
	if text := strings.TrimSpace(m.Text); text != "" {
		return text
	}
	var parts []string
	for _, block := range m.Blocks() {
		switch block.Type {
		case Protocol.BlockText:
			if text := strings.TrimSpace(block.Text); text != "" {
				parts = append(parts, text)
			}
		case Protocol.BlockToolResult:
			if text := strings.TrimSpace(block.Text); text != "" {
				parts = append(parts, "[tool result] "+truncateSummaryRunes(strings.Join(strings.Fields(text), " "), 300))
			}
		case Protocol.BlockToolUse:
			if block.ToolCall != nil && block.ToolCall.Name != "" {
				parts = append(parts, "[tool use] "+block.ToolCall.Name)
			}
		}
	}
	return strings.Join(parts, "\n")
}

func historyStamp(m Storage.Message) string {
	if m.CreatedAt <= 0 {
		return ""
	}
	return "(" + time.UnixMilli(m.CreatedAt).Local().Format("2006-01-02 15:04") + ")"
}

func snippetAround(text, term string, max int) string {
	rs := []rune(strings.Join(strings.Fields(text), " "))
	if len(rs) <= max {
		return string(rs)
	}
	fold := func(in []rune) []rune {
		out := make([]rune, len(in))
		for i, r := range in {
			out[i] = unicode.ToLower(r)
		}
		return out
	}
	start := 0
	if tl := fold([]rune(term)); len(tl) > 0 {
		hay := string(fold(rs))
		if pos := strings.Index(hay, string(tl)); pos >= 0 {
			start = utf8.RuneCountInString(hay[:pos]) - max/3
		}
	}
	if start < 0 {
		start = 0
	}
	end := start + max
	if end > len(rs) {
		end = len(rs)
		if start = end - max; start < 0 {
			start = 0
		}
	}
	out := string(rs[start:end])
	if start > 0 {
		out = "…" + out
	}
	if end < len(rs) {
		out += "…"
	}
	return out
}
