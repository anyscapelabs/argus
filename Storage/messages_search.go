package Storage

import (
	"strings"
)

// messageCols is the column list scanMessages expects, in scan order.
const messageCols = `SELECT m.id, m.agent_id, m.seq, m.role, m.kind, m.blocks_json, m.text, m.status, m.error_message, m.error_code, m.stop_reason, m.model_ref, m.created_at, m.completed_at`

// likeEscape neutralises the LIKE wildcards in a search word so "100%" or
// "snake_case" match literally.
func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// SearchOptions narrows an advanced message search. AfterSeq and BeforeSeq are
// exclusive seq bounds; zero means unbounded. IncludeToolOutput also searches
// blocks_json, so tool results and requests become findable. Limit defaults to
// 8 and is capped at 20.
type SearchOptions struct {
	AfterSeq          int
	BeforeSeq         int
	Limit             int
	IncludeToolOutput bool
}

// SearchMessagesAdvanced finds finished, person-visible messages of one agent
// whose text (or, when IncludeToolOutput is set, blocks) contains every word of
// query, case-insensitively. Results come back newest-first.
func (db *DB) SearchMessagesAdvanced(agentID, query string, opts SearchOptions) ([]Message, error) {
	terms := strings.Fields(query)
	if len(terms) == 0 {
		return nil, nil
	}
	if len(terms) > 6 {
		terms = terms[:6]
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 8
	}
	if limit > 20 {
		limit = 20
	}

	var b strings.Builder
	b.WriteString(messageCols)
	b.WriteString(` FROM messages m WHERE m.agent_id = ? AND m.kind = '' AND m.status = 'complete'`)
	b.WriteString(` AND (TRIM(m.text) <> '' OR (m.blocks_json IS NOT NULL AND TRIM(m.blocks_json) NOT IN ('','[]')))`)
	args := []any{agentID}
	for _, t := range terms {
		pattern := "%" + likeEscape(t) + "%"
		if opts.IncludeToolOutput {
			b.WriteString(` AND (m.text LIKE ? ESCAPE '\' OR m.blocks_json LIKE ? ESCAPE '\')`)
			args = append(args, pattern, pattern)
		} else {
			b.WriteString(` AND m.text LIKE ? ESCAPE '\'`)
			args = append(args, pattern)
		}
	}
	if opts.AfterSeq > 0 {
		b.WriteString(` AND m.seq > ?`)
		args = append(args, opts.AfterSeq)
	}
	if opts.BeforeSeq > 0 {
		b.WriteString(` AND m.seq < ?`)
		args = append(args, opts.BeforeSeq)
	}
	b.WriteString(` ORDER BY m.seq DESC LIMIT ?`)
	args = append(args, limit)
	rows, err := db.conn.Query(b.String(), args...)
	return scanMessages(rows, err)
}

// SearchMessages finds finished, person-visible messages of one agent whose
// text contains every word of query (case-insensitive). It backs callers that
// used the tool-output-free search before blocks were searchable. Results come
// back oldest-first, the same order every other listing here uses.
func (db *DB) SearchMessages(agentID, query string, limit int) ([]Message, error) {
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	msgs, err := db.SearchMessagesAdvanced(agentID, query, SearchOptions{Limit: limit})
	if err != nil {
		return nil, err
	}
	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}
	return msgs, nil
}

// ListMessageRange returns the finished, person-visible messages of one agent
// whose seq lies in [fromSeq, toSeq], oldest-first. Rows whose text is empty but
// whose blocks carry content (tool round-trips) are included: the read path can
// render a short preview without dumping the raw JSON. When the span holds more
// than limit rows the newest limit survive; callers bound the span instead of
// relying on that.
func (db *DB) ListMessageRange(agentID string, fromSeq, toSeq, limit int) ([]Message, error) {
	if limit <= 0 {
		limit = 40
	}
	rows, err := db.conn.Query(
		messageCols+` FROM messages m WHERE m.agent_id = ? AND m.kind = '' AND m.status = 'complete'`+
			` AND (TRIM(m.text) <> '' OR (m.blocks_json IS NOT NULL AND TRIM(m.blocks_json) NOT IN ('','[]')))`+
			` AND m.seq BETWEEN ? AND ? ORDER BY m.seq DESC LIMIT ?`,
		agentID, fromSeq, toSeq, limit,
	)
	return scanMessages(rows, err)
}
