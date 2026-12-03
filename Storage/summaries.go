package Storage

import "database/sql"

// ConversationSummary is the rolling, compact memory of a conversation. It
// covers every message up to CoveredSeq, so a later turn can replay only the
// recent window and still know what came before. ThreadID is "" for the
// agent's default conversation.
type ConversationSummary struct {
	AgentID    string
	ThreadID   string
	CoveredSeq int
	Text       string
	Tokens     int
	UpdatedAt  int64
}

// GetConversationSummary reads the summary for one agent/thread, if it exists.
func GetConversationSummary(q RowsDB, agentID, threadID string) (ConversationSummary, bool, error) {
	var s ConversationSummary
	err := q.QueryRow(
		`SELECT agent_id, thread_id, covered_seq, text, tokens, updated_at
		 FROM conversation_summaries WHERE agent_id = ? AND thread_id = ?`,
		agentID, threadID,
	).Scan(&s.AgentID, &s.ThreadID, &s.CoveredSeq, &s.Text, &s.Tokens, &s.UpdatedAt)
	if err == sql.ErrNoRows {
		return ConversationSummary{}, false, nil
	}
	if err != nil {
		return ConversationSummary{}, false, err
	}
	return s, true, nil
}

// UpsertConversationSummary stores a summary update. The guarded UPDATE makes
// the covered_seq monotonic: an older summary that races a newer one is
// dropped instead of moving the window backwards.
func UpsertConversationSummary(db *DB, s ConversationSummary) error {
	_, err := db.conn.Exec(
		`INSERT INTO conversation_summaries (agent_id, thread_id, covered_seq, text, tokens, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(agent_id, thread_id) DO UPDATE SET
			covered_seq = excluded.covered_seq,
			text = excluded.text,
			tokens = excluded.tokens,
			updated_at = excluded.updated_at
		 WHERE excluded.covered_seq >= conversation_summaries.covered_seq`,
		s.AgentID, s.ThreadID, s.CoveredSeq, s.Text, s.Tokens, s.UpdatedAt,
	)
	return err
}

// EstimateTextTokens is the same rough 4-bytes-per-token estimate the memory
// and history budgets use. It steers a budget, it does not bill.
func EstimateTextTokens(s string) int {
	if s == "" {
		return 0
	}
	return (len([]byte(s)) + 3) / 4
}
