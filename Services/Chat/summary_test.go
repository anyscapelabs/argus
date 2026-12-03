package Chat

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/anyscapelabs/argus/Protocol"
	"github.com/anyscapelabs/argus/Storage"
)

func blocksJSON(t *testing.T, blocks ...Protocol.Block) string {
	t.Helper()
	raw, err := json.Marshal(blocks)
	if err != nil {
		t.Fatalf("marshal blocks: %v", err)
	}
	return string(raw)
}

func TestFallbackSummaryUsesRecentUsersAndLastAssistant(t *testing.T) {
	var rows []Storage.Message
	for i := 1; i <= 25; i++ {
		rows = append(rows, Storage.Message{Seq: i, Role: "user", Text: fmt.Sprintf("question %d", i)})
	}
	rows = append(rows, Storage.Message{Seq: 26, Role: "assistant", Text: "final answer"})

	got := fallbackSummary(rows)
	if !strings.Contains(got, "- [6] user: question 6") {
		t.Fatalf("fallback dropped too many user messages: %q", got)
	}
	if strings.Contains(got, "- [5] user: question 5") {
		t.Fatalf("fallback kept more than the last 20 user messages: %q", got)
	}
	if !strings.Contains(got, "- [26] assistant: final answer") {
		t.Fatalf("fallback missing the last assistant message: %q", got)
	}
}

func TestFallbackSummaryNeverEmptyWhenRowsExist(t *testing.T) {
	rows := []Storage.Message{{
		Seq: 1, Role: "assistant",
		BlocksJSON: blocksJSON(t, Protocol.Block{Type: Protocol.BlockText, Text: "block-only answer"}),
	}}
	if got := fallbackSummary(rows); got == "" {
		t.Fatal("fallback was empty even though a row carried content")
	}
}

func TestSummaryTranscriptTruncatesLongText(t *testing.T) {
	longUser := strings.Repeat("a", 1000)
	longTool := strings.Repeat("b", 1000)
	rows := []Storage.Message{
		{Seq: 1, Role: "user", Text: longUser},
		{Seq: 2, Role: "user", BlocksJSON: blocksJSON(t, Protocol.Block{Type: Protocol.BlockToolResult, Text: longTool})},
	}

	got := summaryTranscript(rows, "", 0)
	if strings.Contains(got, longUser) || strings.Contains(got, longTool) {
		t.Fatal("long text was not truncated")
	}
	if !strings.Contains(got, strings.Repeat("a", 400)+"…") {
		t.Fatal("user text was not capped at 400 chars")
	}
	if !strings.Contains(got, "[tool result] "+strings.Repeat("b", 200)+"…") {
		t.Fatal("tool result was not capped at 200 chars")
	}
}

func TestSummaryTranscriptStopsAtPromptBudget(t *testing.T) {
	var rows []Storage.Message
	for i := 1; i <= 100; i++ {
		rows = append(rows, Storage.Message{Seq: i, Role: "user", Text: strings.Repeat("x", 400)})
	}
	got := summaryTranscript(rows, "", 0)
	if len(got) > summaryPromptChars {
		t.Fatalf("transcript = %d bytes, over the %d budget", len(got), summaryPromptChars)
	}
	if got == "" {
		t.Fatal("transcript should keep at least one row")
	}
}

func TestMaybeSummarizeNoopsWithoutDB(t *testing.T) {
	s := &Service{}
	// Must not panic or block when the service has no database.
	s.maybeSummarize(context.Background(), "default", "", 100)
}

func TestMaybeSummarizeBelowThresholdsWritesNothing(t *testing.T) {
	s, db := newVoiceTestService(t)
	for i := 1; i <= 3; i++ {
		if err := db.InsertMessage(Storage.Message{
			ID: fmt.Sprintf("m%d", i), AgentID: "default", Seq: i, Role: "user",
			Text: fmt.Sprintf("short message %d", i), BlocksJSON: "[]", Status: "complete",
		}); err != nil {
			t.Fatal(err)
		}
	}
	s.maybeSummarize(context.Background(), "default", "", 100)
	if _, found, err := Storage.GetConversationSummary(db.SQL(), "default", ""); err != nil || found {
		t.Fatalf("a too-small conversation produced a summary: found=%v err=%v", found, err)
	}
}
