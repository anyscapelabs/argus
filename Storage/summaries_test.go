package Storage

import "testing"

func TestMigration30CreatesConversationSummaries(t *testing.T) {
	db := openTestDB(t)
	var name string
	err := db.conn.QueryRow(
		`SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'conversation_summaries'`,
	).Scan(&name)
	if err != nil {
		t.Fatalf("conversation_summaries table missing: %v", err)
	}
}

func TestConversationSummaryUpsertAndGet(t *testing.T) {
	db := openTestDB(t)
	want := ConversationSummary{
		AgentID: "default", ThreadID: "t1", CoveredSeq: 42,
		Text: "decisions and facts", Tokens: 4, UpdatedAt: 1234,
	}
	if err := UpsertConversationSummary(db, want); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	got, found, err := GetConversationSummary(db.SQL(), "default", "t1")
	if err != nil || !found {
		t.Fatalf("get: found=%v err=%v", found, err)
	}
	if got != want {
		t.Fatalf("summary = %+v, want %+v", got, want)
	}
	if _, found, err := GetConversationSummary(db.SQL(), "default", "other"); err != nil || found {
		t.Fatalf("unexpected summary for another thread: found=%v err=%v", found, err)
	}
}

func TestUpsertConversationSummaryNeverMovesBackwards(t *testing.T) {
	db := openTestDB(t)
	if err := UpsertConversationSummary(db, ConversationSummary{
		AgentID: "default", ThreadID: "", CoveredSeq: 10, Text: "newer", Tokens: 1,
	}); err != nil {
		t.Fatalf("first upsert: %v", err)
	}
	if err := UpsertConversationSummary(db, ConversationSummary{
		AgentID: "default", ThreadID: "", CoveredSeq: 5, Text: "older", Tokens: 1,
	}); err != nil {
		t.Fatalf("stale upsert: %v", err)
	}
	got, _, err := GetConversationSummary(db.SQL(), "default", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.CoveredSeq != 10 || got.Text != "newer" {
		t.Fatalf("summary moved backwards: %+v", got)
	}

	// An equal covered_seq may still refresh the text (the same window was
	// regenerated) but can never regress.
	if err := UpsertConversationSummary(db, ConversationSummary{
		AgentID: "default", ThreadID: "", CoveredSeq: 10, Text: "refreshed", Tokens: 2,
	}); err != nil {
		t.Fatalf("equal upsert: %v", err)
	}
	got, _, err = GetConversationSummary(db.SQL(), "default", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "refreshed" || got.Tokens != 2 {
		t.Fatalf("equal-seq refresh not applied: %+v", got)
	}
}

func TestEstimateTextTokens(t *testing.T) {
	if got := EstimateTextTokens(""); got != 0 {
		t.Fatalf("empty estimate = %d, want 0", got)
	}
	if got := EstimateTextTokens("abcd"); got != 1 {
		t.Fatalf("4-byte estimate = %d, want 1", got)
	}
	if got := EstimateTextTokens("abcdefgh"); got != 2 {
		t.Fatalf("8-byte estimate = %d, want 2", got)
	}
}
