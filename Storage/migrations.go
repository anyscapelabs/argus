package Storage

import (
	"database/sql"
	"fmt"
	"strings"
)

// DefaultAgentAvatar is the avatar every agent profile falls back to when no
// explicit avatar exists: the bundled argus logo, stored in the DB so every
// surface reads the same value instead of hardcoding its own guess.
const DefaultAgentAvatar = "/argus-logo.svg"

func (db *DB) migrate() error {
	var version int
	if err := db.conn.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return fmt.Errorf("storage: could not read schema version: %w", err)
	}

	migrations := []func(*DB) error{
		migration1,
		migration2,
		migration3,
		migration4,
		migration5,
		migration6,
		migration7,
		migration8,
		migration9,
		migration10,
		migration11,
		migration12,
		migration13,
		migration14,
		migration15,
		migration16,
		migration17,
		migration18,
		migration19,
		migration20,
		migration21,
		migration22,
		migration23,
		migration24,
		migration25,
		migration26,
		migration27,
		migration28,
		migration29,
		migration30,
	}

	for i := version; i < len(migrations); i++ {
		if err := migrations[i](db); err != nil {
			return fmt.Errorf("storage: migration %d failed: %w", i+1, err)
		}
		if _, err := db.conn.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
			return fmt.Errorf("storage: could not bump schema version: %w", err)
		}
	}
	return nil
}

// migration30 adds the rolling conversation summary: one compact, durable
// memory per (agent, thread) that covers every message up to covered_seq. It
// lets a long chat keep context while replaying only a recent token window.
func migration30(db *DB) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS conversation_summaries (
			agent_id TEXT NOT NULL,
			thread_id TEXT NOT NULL DEFAULT '',
			covered_seq INTEGER NOT NULL,
			text TEXT NOT NULL,
			tokens INTEGER NOT NULL DEFAULT 0,
			updated_at INTEGER NOT NULL,
			PRIMARY KEY (agent_id, thread_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_conversation_summaries_agent ON conversation_summaries(agent_id)`,
	}
	return db.WithTx(func(tx *sql.Tx) error {
		for _, q := range statements {
			if _, err := tx.Exec(q); err != nil {
				return err
			}
		}
		return nil
	})
}

func migration1(db *DB) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS provider_configs (
			provider_id TEXT PRIMARY KEY,
			secret_ref TEXT NOT NULL,
			key_last4 TEXT NOT NULL,
			validated_at TEXT NOT NULL,
			base_url_override TEXT
		)`,
		`CREATE TABLE IF NOT EXISTS model_slots (
			slot TEXT PRIMARY KEY,
			model_ref TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS custom_models (
			provider_id TEXT NOT NULL,
			model_id TEXT NOT NULL,
			display_name TEXT NOT NULL,
			context_window INTEGER,
			max_output INTEGER,
			tools INTEGER NOT NULL,
			vision INTEGER NOT NULL,
			reasoning INTEGER NOT NULL,
			price_input REAL,
			price_output REAL,
			created_at TEXT NOT NULL,
			PRIMARY KEY(provider_id, model_id)
		)`,
		`CREATE TABLE IF NOT EXISTS provider_selected_models (
			provider_id TEXT NOT NULL,
			model_ref TEXT NOT NULL,
			position INTEGER NOT NULL,
			selected_at TEXT NOT NULL,
			PRIMARY KEY(provider_id, model_ref)
		)`,
		`CREATE TABLE IF NOT EXISTS agent_profiles (
			id TEXT PRIMARY KEY,
			avatar TEXT NOT NULL DEFAULT '',
			agent_name TEXT NOT NULL DEFAULT '',
			model_ref TEXT,
			updated_at TEXT NOT NULL
		)`,
	}
	for _, q := range statements {
		if _, err := db.conn.Exec(q); err != nil {
			return err
		}
	}
	return nil
}

func migration2(db *DB) error {
	statements := []string{
		`ALTER TABLE agent_profiles ADD COLUMN system_prompt TEXT NOT NULL DEFAULT ''`,
		`CREATE TABLE IF NOT EXISTS messages (
			id TEXT PRIMARY KEY,
			agent_id TEXT NOT NULL REFERENCES agent_profiles(id) ON DELETE CASCADE,
			seq INTEGER NOT NULL,
			role TEXT NOT NULL CHECK (role IN ('user','assistant')),
			blocks_json TEXT NOT NULL,
			text TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL CHECK (status IN ('complete','streaming','error','cancelled','interrupted')),
			stop_reason TEXT,
			model_ref TEXT,
			created_at INTEGER NOT NULL,
			completed_at INTEGER,
			UNIQUE (agent_id, seq)
		)`,
		`CREATE TABLE IF NOT EXISTS model_requests (
			id TEXT PRIMARY KEY,
			agent_id TEXT NOT NULL REFERENCES agent_profiles(id) ON DELETE CASCADE,
			message_id TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
			attempt INTEGER NOT NULL DEFAULT 1,
			provider_id TEXT NOT NULL,
			model_id TEXT NOT NULL,
			model_ref TEXT NOT NULL,
			adapter_family TEXT NOT NULL,
			base_host TEXT NOT NULL,
			slot TEXT,
			reasoning_level TEXT,
			temperature REAL,
			max_output_tokens INTEGER,
			system_prompt TEXT NOT NULL DEFAULT '',
			context_through_seq INTEGER NOT NULL,
			context_message_count INTEGER NOT NULL,
			status TEXT NOT NULL CHECK (status IN ('started','success','error','cancelled','interrupted')),
			http_status INTEGER,
			provider_request_id TEXT,
			stop_reason TEXT,
			error_code TEXT,
			error_message TEXT,
			error_retryable INTEGER,
			error_raw TEXT,
			usage_source TEXT NOT NULL DEFAULT 'missing' CHECK (usage_source IN ('provider','missing')),
			input_tokens INTEGER,
			cache_read_tokens INTEGER,
			cache_write_tokens INTEGER,
			output_tokens INTEGER,
			reasoning_tokens INTEGER,
			usage_raw_json TEXT,
			cost_usd REAL,
			price_json TEXT,
			started_at INTEGER NOT NULL,
			first_byte_at INTEGER,
			first_token_at INTEGER,
			completed_at INTEGER
		)`,
		`CREATE INDEX IF NOT EXISTS idx_messages_agent_seq ON messages(agent_id, seq)`,
		`CREATE INDEX IF NOT EXISTS idx_requests_agent ON model_requests(agent_id, started_at)`,
		`CREATE INDEX IF NOT EXISTS idx_requests_message ON model_requests(message_id)`,
		`CREATE INDEX IF NOT EXISTS idx_requests_status ON model_requests(status)`,
	}
	for _, q := range statements {
		if _, err := db.conn.Exec(q); err != nil {
			if strings.Contains(err.Error(), "duplicate column name") {
				continue
			}
			return err
		}
	}
	return nil
}

func migration3(db *DB) error {
	stmt := `ALTER TABLE messages ADD COLUMN error_message TEXT NOT NULL DEFAULT ''`
	if _, err := db.conn.Exec(stmt); err != nil {
		if strings.Contains(err.Error(), "duplicate column name") {
			return nil
		}
		return err
	}
	return nil
}

func migration4(db *DB) error {
	stmt := `CREATE TABLE IF NOT EXISTS permission_grants (
		agent_id TEXT NOT NULL,
		tool TEXT NOT NULL,
		mode TEXT NOT NULL CHECK (mode IN ('allow','deny')),
		created_at INTEGER NOT NULL,
		PRIMARY KEY (agent_id, tool)
	)`
	if _, err := db.conn.Exec(stmt); err != nil {
		return err
	}
	return nil
}

func migration5(db *DB) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS permission_notices (
			id TEXT PRIMARY KEY,
			agent_id TEXT NOT NULL,
			agent_name TEXT NOT NULL DEFAULT '',
			tool TEXT NOT NULL,
			command TEXT NOT NULL DEFAULT '',
			decision TEXT NOT NULL,
			created_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_notices_agent ON permission_notices(agent_id, created_at)`,
	}
	for _, q := range statements {
		if _, err := db.conn.Exec(q); err != nil {
			return err
		}
	}
	return nil
}

// migration6 turns the permission decision log into a general notice log: an
// MCP sign-in that settled is the same kind of fact the user may want to see
// again after a restart, and a restored card needs to know which row produced
// it. Rows written before this migration read back as kind "permission".
func migration6(db *DB) error {
	statements := []string{
		`ALTER TABLE permission_notices ADD COLUMN kind TEXT NOT NULL DEFAULT 'permission'`,
		`ALTER TABLE permission_notices ADD COLUMN notice_text TEXT NOT NULL DEFAULT ''`,
	}
	for _, q := range statements {
		if _, err := db.conn.Exec(q); err != nil {
			if strings.Contains(err.Error(), "duplicate column name") {
				continue
			}
			return err
		}
	}
	return nil
}

// migration8 creates the durable-fact store. One row per key, upserted by the
// agent's remember tool, so a changed preference overwrites the old one
// instead of contradicting it later.
func migration8(db *DB) error {
	stmt := `CREATE TABLE IF NOT EXISTS user_memories (
		key TEXT PRIMARY KEY,
		value TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL
	)`
	if _, err := db.conn.Exec(stmt); err != nil {
		return err
	}
	return nil
}

// migration9 creates the scheduler store. Routines and reminders the user
// asks the agent for live here, with next_run_at as the single source of
// truth: schedules survive restarts and missed fires catch up instead of
// being lost with an in-memory timer. schedule_json is opaque to storage —
// the Scheduler spec package owns its shape.
func migration9(db *DB) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS scheduled_tasks (
			id TEXT PRIMARY KEY,
			agent_id TEXT NOT NULL,
			kind TEXT NOT NULL CHECK (kind IN ('routine','reminder')),
			title TEXT NOT NULL,
			prompt TEXT NOT NULL,
			schedule_json TEXT NOT NULL,
			next_run_at INTEGER NOT NULL DEFAULT 0,
			last_run_at INTEGER NOT NULL DEFAULT 0,
			last_status TEXT NOT NULL DEFAULT '',
			paused INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_scheduled_due ON scheduled_tasks(next_run_at)`,
		`CREATE TABLE IF NOT EXISTS scheduled_runs (
			id TEXT PRIMARY KEY,
			task_id TEXT NOT NULL REFERENCES scheduled_tasks(id) ON DELETE CASCADE,
			agent_id TEXT NOT NULL,
			message_id TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL CHECK (status IN ('started','success','error')),
			error TEXT NOT NULL DEFAULT '',
			started_at INTEGER NOT NULL,
			completed_at INTEGER
		)`,
		`CREATE INDEX IF NOT EXISTS idx_runs_task ON scheduled_runs(task_id, started_at)`,
	}
	for _, q := range statements {
		if _, err := db.conn.Exec(q); err != nil {
			return err
		}
	}
	return nil
}

// migration10 adds the message kind. An empty kind is an ordinary turn: the
// user typed it or the agent wrote it, and it belongs in the transcript.
// "steering" marks a row the app wrote on the user's behalf when something
// out of band finished — an MCP connection settling, for example. The model
// reads those rows so it knows what happened; the chat UI hides them.
// SQLite cannot attach a CHECK to an added column, so the allowed values are
// enforced by the Storage constants rather than by the schema.
func migration10(db *DB) error {
	stmt := `ALTER TABLE messages ADD COLUMN kind TEXT NOT NULL DEFAULT ''`
	if _, err := db.conn.Exec(stmt); err != nil {
		if strings.Contains(err.Error(), "duplicate column name") {
			return nil
		}
		return err
	}
	return nil
}

// migration11 creates the artifacts tables. An artifact is one document the
// agent wrote: the body is canonical Markdown, and every other file type the
// user exports is derived from that body rather than authored separately.
// artifact_versions holds the body an edit replaced, so a rewrite stays
// undoable; the count is pruned by Storage.MaxArtifactVersions.
func migration11(db *DB) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS artifacts (
			id TEXT PRIMARY KEY,
			agent_id TEXT NOT NULL,
			title TEXT NOT NULL DEFAULT '',
			format TEXT NOT NULL DEFAULT 'markdown',
			body TEXT NOT NULL,
			words INTEGER NOT NULL DEFAULT 0,
			bytes INTEGER NOT NULL DEFAULT 0,
			version INTEGER NOT NULL DEFAULT 1,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_artifacts_agent ON artifacts(agent_id, updated_at DESC)`,
		`CREATE TABLE IF NOT EXISTS artifact_versions (
			id TEXT PRIMARY KEY,
			artifact_id TEXT NOT NULL,
			version INTEGER NOT NULL,
			title TEXT NOT NULL DEFAULT '',
			body TEXT NOT NULL,
			words INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_artifact_versions ON artifact_versions(artifact_id, version DESC)`,
	}
	for _, q := range statements {
		if _, err := db.conn.Exec(q); err != nil {
			return err
		}
	}
	return nil
}

// migration12 gives artifacts their metadata column. The validator reads a
// document's front matter and strips it from the body, so without somewhere to
// keep it a "paper: a4" or "author:" line would be parsed, checked and then
// thrown away — the worst possible outcome for a key the writer was told exists.
// It holds a JSON object of the approved keys; an empty object means a document
// with no metadata, which every exporter reads as its own default.
func migration12(db *DB) error {
	stmt := `ALTER TABLE artifacts ADD COLUMN meta TEXT NOT NULL DEFAULT '{}'`
	if _, err := db.conn.Exec(stmt); err != nil {
		if strings.Contains(err.Error(), "duplicate column name") {
			return nil
		}
		return err
	}
	return nil
}

// migration13 creates the account_entitlements cache used for offline auth. One
// row holds the last successful entitlements snapshot as JSON plus the unix
// timestamp it was fetched, so a paired app can boot without the network.
func migration13(db *DB) error {
	stmt := `CREATE TABLE IF NOT EXISTS account_entitlements (
		id TEXT PRIMARY KEY,
		payload TEXT NOT NULL,
		fetched_at INTEGER NOT NULL
	)`
	if _, err := db.conn.Exec(stmt); err != nil {
		return err
	}
	return nil
}

// migration14 adds the attachments table (files the user uploaded into a chat)
// and lets artifacts describe slide decks.
//
// An attachment is the metadata for one uploaded file. The bytes live on disk,
// never in SQLite: a 10 MB scan does not belong in a row next to message text.
// data_path names that file, and extracted_text is what the agent actually reads
// for a PDF or DOCX — held here so the same upload can be replayed into history
// without re-parsing the file every turn.
//
// The artifacts change widens the single "markdown" authoring format to include
// slide decks. A deck is authored as slide JSON, but its stored body is the same
// body column (JSON there, not markdown); file_path holds the generated .pptx so
// the user can save it without LibreOffice re-rendering it each time.
func migration14(db *DB) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS attachments (
			id TEXT PRIMARY KEY,
			agent_id TEXT NOT NULL REFERENCES agent_profiles(id) ON DELETE CASCADE,
			filename TEXT NOT NULL,
			mime_type TEXT NOT NULL,
			size_bytes INTEGER NOT NULL DEFAULT 0,
			data_path TEXT NOT NULL,
			extracted_text TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_attachments_agent ON attachments(agent_id, created_at DESC)`,
	}
	for _, q := range statements {
		if _, err := db.conn.Exec(q); err != nil {
			return err
		}
	}
	// kind is "document" (the default) or "deck". file_path is where a derived
	// binary — the generated .pptx — was stored, empty for plain documents.
	alters := []string{
		`ALTER TABLE artifacts ADD COLUMN kind TEXT NOT NULL DEFAULT 'document'`,
		`ALTER TABLE artifacts ADD COLUMN file_path TEXT NOT NULL DEFAULT ''`,
	}
	for _, stmt := range alters {
		if _, err := db.conn.Exec(stmt); err != nil {
			if strings.Contains(err.Error(), "duplicate column name") {
				continue
			}
			return err
		}
	}
	return nil
}

// migration15 adds structured, agent-scoped memories, records which memories a
// request actually saw, and persists one reversible reaction per message.
func migration15(db *DB) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS memory_items (
			id TEXT PRIMARY KEY,
			agent_id TEXT NOT NULL REFERENCES agent_profiles(id) ON DELETE CASCADE,
			key TEXT NOT NULL,
			value TEXT NOT NULL,
			scope TEXT NOT NULL CHECK (scope IN ('always','contextual')),
			confidence REAL NOT NULL CHECK (confidence >= 0 AND confidence <= 1),
			source_type TEXT NOT NULL,
			source_message_id TEXT NOT NULL DEFAULT '',
			source_run_id TEXT NOT NULL DEFAULT '',
			revision INTEGER NOT NULL DEFAULT 1,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			UNIQUE(agent_id, key)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_memory_items_agent ON memory_items(agent_id, updated_at DESC)`,
		`CREATE TABLE IF NOT EXISTS memory_exposures (
			request_id TEXT NOT NULL REFERENCES model_requests(id) ON DELETE CASCADE,
			memory_id TEXT NOT NULL REFERENCES memory_items(id) ON DELETE CASCADE,
			memory_revision INTEGER NOT NULL,
			position INTEGER NOT NULL,
			score INTEGER NOT NULL,
			estimated_tokens INTEGER NOT NULL,
			created_at INTEGER NOT NULL,
			PRIMARY KEY(request_id, memory_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_memory_exposures_item ON memory_exposures(memory_id, memory_revision)`,
		`CREATE TABLE IF NOT EXISTS message_reactions (
			message_id TEXT PRIMARY KEY REFERENCES messages(id) ON DELETE CASCADE,
			emoji TEXT NOT NULL CHECK (emoji <> ''),
			signal INTEGER NOT NULL DEFAULT 0 CHECK (signal IN (-1,0,1)),
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_message_reactions_updated ON message_reactions(updated_at DESC)`,
		`INSERT OR IGNORE INTO agent_profiles (id, avatar, agent_name, updated_at)
		 SELECT 'default', '` + DefaultAgentAvatar + `', 'Argus', CURRENT_TIMESTAMP
		 WHERE EXISTS (SELECT 1 FROM user_memories)`,
		`INSERT OR IGNORE INTO memory_items (
			id, agent_id, key, value, scope, confidence, source_type,
			source_message_id, source_run_id, revision, created_at, updated_at
		) SELECT 'legacy:default:' || key, 'default', key, value, 'always', 0.70,
			'legacy', '', '', 1, created_at, updated_at FROM user_memories
			WHERE EXISTS (SELECT 1 FROM agent_profiles WHERE id = 'default')`,
	}
	for _, q := range statements {
		if _, err := db.conn.Exec(q); err != nil {
			return err
		}
	}
	return nil
}

// migration16 adds the per-agent seq counter the send path allocates message
// sequence numbers from. Before this, NextSeq computed MAX(seq)+1 on every
// insert — one full index scan per row written. The counter is initialised
// from the current maximum so existing agents keep their numbering.
func migration16(db *DB) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS seq_counters (
			agent_id TEXT PRIMARY KEY,
			next_seq INTEGER NOT NULL DEFAULT 1
		)`,
		`INSERT OR IGNORE INTO seq_counters (agent_id, next_seq)
			SELECT agent_id, MAX(seq) + 1 FROM messages GROUP BY agent_id`,
	}
	for _, q := range statements {
		if _, err := db.conn.Exec(q); err != nil {
			return err
		}
	}
	return nil
}

func migration17(db *DB) error {
	stmt := `ALTER TABLE messages ADD COLUMN error_code TEXT NOT NULL DEFAULT ''`
	if _, err := db.conn.Exec(stmt); err != nil {
		if strings.Contains(err.Error(), "duplicate column name") {
			return nil
		}
		return err
	}
	return nil
}

// migration18 adds agent skill activation overrides, 'avoid' scope support
// on memory_items, and learned MCP tool recovery lessons.
func migration18(db *DB) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS agent_skills (
			agent_id TEXT NOT NULL REFERENCES agent_profiles(id) ON DELETE CASCADE,
			skill_id TEXT NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 1,
			updated_at INTEGER NOT NULL,
			PRIMARY KEY (agent_id, skill_id)
		)`,
		`CREATE TABLE IF NOT EXISTS learned_tool_lessons (
			agent_id TEXT NOT NULL REFERENCES agent_profiles(id) ON DELETE CASCADE,
			server_id TEXT NOT NULL,
			tool_name TEXT NOT NULL,
			lesson TEXT NOT NULL,
			hit_count INTEGER NOT NULL DEFAULT 1,
			updated_at INTEGER NOT NULL,
			PRIMARY KEY (agent_id, tool_name)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tool_lessons_server ON learned_tool_lessons(agent_id, server_id, updated_at DESC)`,
		`CREATE TABLE IF NOT EXISTS memory_avoid_rules (
			id TEXT PRIMARY KEY,
			agent_id TEXT NOT NULL REFERENCES agent_profiles(id) ON DELETE CASCADE,
			key TEXT NOT NULL,
			value TEXT NOT NULL,
			updated_at INTEGER NOT NULL,
			UNIQUE(agent_id, key)
		)`,
	}
	for _, q := range statements {
		if _, err := db.conn.Exec(q); err != nil {
			return err
		}
	}
	return nil
}

// migration19 adds the multi-agent delegation and multi-account integration
// schema: routable @handles on agent profiles, the agent_messages inbox that
// carries delegation requests, reports and mid-run steering, the per-account
// MCP connection registry with per-agent access-tier bindings, agent-scoped
// working memory, and one telemetry row per agent run. It also backfills a
// handle for every profile that predates the column, so no agent is left
// unaddressable.
func migration19(db *DB) error {
	statements := []string{
		`ALTER TABLE agent_profiles ADD COLUMN handle TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE agent_profiles ADD COLUMN role TEXT NOT NULL DEFAULT ''`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_agent_profiles_handle ON agent_profiles(handle) WHERE handle != ''`,
		`CREATE TABLE IF NOT EXISTS agent_messages (
			id TEXT PRIMARY KEY,
			thread_id TEXT NOT NULL,
			parent_message_id TEXT NOT NULL DEFAULT '',
			from_agent_id TEXT NOT NULL,
			to_agent_id TEXT NOT NULL,
			kind TEXT NOT NULL,
			body TEXT NOT NULL,
			status TEXT NOT NULL DEFAULT 'queued',
			report_back INTEGER NOT NULL DEFAULT 0,
			urgent INTEGER NOT NULL DEFAULT 0,
			hops INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			delivered_at INTEGER NOT NULL DEFAULT 0,
			completed_at INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS idx_agent_messages_inbox ON agent_messages(to_agent_id, status, created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_agent_messages_thread ON agent_messages(thread_id, created_at)`,
		`CREATE TABLE IF NOT EXISTS mcp_connections (
			id TEXT PRIMARY KEY,
			server_id TEXT NOT NULL,
			label TEXT NOT NULL DEFAULT '',
			account_email TEXT NOT NULL DEFAULT '',
			expected_email TEXT NOT NULL DEFAULT '',
			scopes TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'connected',
			created_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_mcp_connections_server ON mcp_connections(server_id)`,
		`CREATE TABLE IF NOT EXISTS agent_connections (
			agent_id TEXT NOT NULL,
			connection_id TEXT NOT NULL,
			access_level TEXT NOT NULL DEFAULT 'draft',
			created_at INTEGER NOT NULL,
			PRIMARY KEY (agent_id, connection_id),
			FOREIGN KEY (connection_id) REFERENCES mcp_connections(id) ON DELETE CASCADE
		)`,
		`CREATE TABLE IF NOT EXISTS agent_memory (
			agent_id TEXT NOT NULL,
			mem_key TEXT NOT NULL,
			mem_value TEXT NOT NULL,
			updated_at INTEGER NOT NULL,
			PRIMARY KEY (agent_id, mem_key)
		)`,
		`CREATE TABLE IF NOT EXISTS agent_run_metrics (
			run_id TEXT PRIMARY KEY,
			agent_id TEXT NOT NULL,
			thread_id TEXT NOT NULL DEFAULT '',
			rounds INTEGER NOT NULL DEFAULT 0,
			input_tokens INTEGER NOT NULL DEFAULT 0,
			output_tokens INTEGER NOT NULL DEFAULT 0,
			tool_calls INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			status TEXT NOT NULL DEFAULT 'completed',
			created_at INTEGER NOT NULL
		)`,
	}
	for _, q := range statements {
		if _, err := db.conn.Exec(q); err != nil {
			if strings.Contains(err.Error(), "duplicate column name") {
				continue
			}
			return err
		}
	}
	return backfillAgentHandles(db.conn)
}

// migration20 finishes the persistence model introduced by migration19. A
// hidden profile owns user-wide memories so the existing foreign keys remain
// useful, role instructions no longer have to compete with the general system
// prompt, and the temporary agent_memory sketchpad is folded into memory_items.
// Connection labels are made unique per server after disambiguating any rows
// created by the earlier unconstrained schema.
func migration20(db *DB) error {
	statements := []string{
		`ALTER TABLE agent_profiles ADD COLUMN role_instructions TEXT NOT NULL DEFAULT ''`,
		`INSERT OR IGNORE INTO agent_profiles
			(id, avatar, agent_name, model_ref, system_prompt, updated_at, handle, role, role_instructions)
		 VALUES ('default', '` + DefaultAgentAvatar + `', 'Argus', NULL, '', CURRENT_TIMESTAMP, '', '', '')`,
		`INSERT OR IGNORE INTO agent_profiles
			(id, avatar, agent_name, model_ref, system_prompt, updated_at, handle, role, role_instructions)
		 VALUES ('__global_memory__', '', '', NULL, '', CURRENT_TIMESTAMP, '', '', '')`,
		`INSERT OR IGNORE INTO memory_items (
			id, agent_id, key, value, scope, confidence, source_type,
			source_message_id, source_run_id, revision, created_at, updated_at
		 ) SELECT 'agent-note:' || agent_id || ':' || mem_key, agent_id, 'agent_note:' || mem_key,
			mem_value, 'always', 1.0, 'agent_note', mem_key, '', 1, updated_at, updated_at
		 FROM agent_memory`,
		`DROP TABLE IF EXISTS agent_memory`,
		`UPDATE mcp_connections AS current
		 SET label = current.label || ' ' || current.id
		 WHERE TRIM(current.label) <> '' AND EXISTS (
			SELECT 1 FROM mcp_connections AS earlier
			WHERE earlier.server_id = current.server_id
			  AND lower(TRIM(earlier.label)) = lower(TRIM(current.label))
			  AND (earlier.created_at < current.created_at
			       OR (earlier.created_at = current.created_at AND earlier.id < current.id))
		 )`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_mcp_connections_server_label
		 ON mcp_connections(server_id, label COLLATE NOCASE) WHERE TRIM(label) <> ''`,
	}
	for _, q := range statements {
		if _, err := db.conn.Exec(q); err != nil {
			if strings.Contains(err.Error(), "duplicate column name") {
				continue
			}
			return err
		}
	}
	return backfillAgentHandles(db.conn)
}

// migration21 makes the default agent's avatar a DB-owned value. Old installs
// were seeded with the retired /logo.png asset (or none at all), which every
// avatar surface then had to patch with its own fallback; the DB now holds
// the real avatar and reads stop guessing.
func migration21(db *DB) error {
	statements := []string{
		fmt.Sprintf(`UPDATE agent_profiles
		 SET avatar = '%s'
		 WHERE id <> '%s' AND avatar IN ('', '/logo.png')`, DefaultAgentAvatar, GlobalMemoryAgentID),
		fmt.Sprintf(`INSERT OR IGNORE INTO agent_profiles
			(id, avatar, agent_name, updated_at)
		 VALUES ('default', '%s', 'Argus', CURRENT_TIMESTAMP)`, DefaultAgentAvatar),
	}
	for _, q := range statements {
		if _, err := db.conn.Exec(q); err != nil {
			return err
		}
	}
	return nil
}

// migration22 adds the custom MCP server registry: servers the user added
// themselves (a remote URL or a local stdio command) rather than connectors
// from the bundled catalog. The rows survive restarts, and service startup
// re-registers each one with the MCP manager.
func migration22(db *DB) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS custom_mcp_servers (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			transport TEXT NOT NULL,
			url TEXT NOT NULL DEFAULT '',
			command TEXT NOT NULL DEFAULT '',
			args_json TEXT NOT NULL DEFAULT '[]',
			env_json TEXT NOT NULL DEFAULT '{}',
			created_at INTEGER NOT NULL
		)`,
	}
	for _, q := range statements {
		if _, err := db.conn.Exec(q); err != nil {
			return err
		}
	}
	return nil
}

// migration23 adds the action ledger: actions, receipts and reconciliations.
func migration23(db *DB) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS actions (
			id TEXT PRIMARY KEY,
			agent_id TEXT NOT NULL,
			agent_name TEXT NOT NULL DEFAULT '',
			kind TEXT NOT NULL,
			provider TEXT NOT NULL,
			connection_id TEXT NOT NULL DEFAULT '',
			request_json TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL,
			op_id TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_actions_op ON actions (op_id, kind, provider)`,
		`CREATE TABLE IF NOT EXISTS action_receipts (
			action_id TEXT PRIMARY KEY,
			message_id TEXT NOT NULL DEFAULT '',
			thread_id TEXT NOT NULL DEFAULT '',
			draft_id TEXT NOT NULL DEFAULT '',
			receipt_json TEXT NOT NULL DEFAULT '',
			recorded_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS action_reconciliations (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			action_id TEXT NOT NULL,
			method TEXT NOT NULL,
			found INTEGER NOT NULL,
			verdict TEXT NOT NULL,
			detail TEXT NOT NULL DEFAULT '',
			recorded_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_reconciliations_action ON action_reconciliations (action_id)`,
	}
	for _, q := range statements {
		if _, err := db.conn.Exec(q); err != nil {
			return err
		}
	}
	return nil
}

// migration24 repairs app_settings on databases created before the table
// gained its updated_at column. The column was folded into migration7's
// CREATE TABLE, which never re-runs on existing installs, so every
// SetAppSetting on those databases failed with "no column named updated_at"
// and any preference written through it (muted and pinned agents) was lost.
func migration24(db *DB) error {
	rows, err := db.conn.Query(`PRAGMA table_info(app_settings)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	found := false
	hasUpdatedAt := false
	for rows.Next() {
		var cid int
		var name, ctype string
		var notNull, pk int
		var dfltValue any
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dfltValue, &pk); err != nil {
			return err
		}
		found = true
		if name == "updated_at" {
			hasUpdatedAt = true
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !found || hasUpdatedAt {
		return nil
	}
	if _, err := db.conn.Exec(`ALTER TABLE app_settings ADD COLUMN updated_at INTEGER NOT NULL DEFAULT 0`); err != nil {
		return err
	}
	return nil
}

// migration25 adds the Responsibility Engine: durable long-horizon work.
// responsibilities holds the goal and current state; responsibility_triggers
// what wakes it; responsibility_runs one bounded execution; responsibility_events
// an append-only log; responsibility_approvals one consequential action waiting
// for the user. All agent-scoped and purged on account change. artifacts gains
// a responsibility_id so results live in artifacts, not in the responsibility row.
func migration25(db *DB) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS responsibilities (
			id TEXT PRIMARY KEY,
			agent_id TEXT NOT NULL,
			title TEXT NOT NULL,
			goal TEXT NOT NULL,
			success_criteria_json TEXT NOT NULL DEFAULT '[]',
			status TEXT NOT NULL DEFAULT 'draft',
			status_reason TEXT NOT NULL DEFAULT '',
			progress_json TEXT NOT NULL DEFAULT '{"done":0,"target":0,"unit":""}',
			next_action TEXT NOT NULL DEFAULT '',
			next_run_at INTEGER,
			deadline_at INTEGER,
			budget_json TEXT NOT NULL DEFAULT '{}',
			tool_scope_json TEXT NOT NULL DEFAULT '[]',
			runs_today INTEGER NOT NULL DEFAULT 0,
			runs_day TEXT NOT NULL DEFAULT '',
			consecutive_failures INTEGER NOT NULL DEFAULT 0,
			spend_today_usd REAL NOT NULL DEFAULT 0,
			origin_message_id TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			completed_at INTEGER,
			version INTEGER NOT NULL DEFAULT 0,
			paused_from TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_responsibilities_agent ON responsibilities(agent_id, status, updated_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_responsibilities_due ON responsibilities(status, next_run_at)`,
		`CREATE TABLE IF NOT EXISTS responsibility_triggers (
			id TEXT PRIMARY KEY,
			responsibility_id TEXT NOT NULL REFERENCES responsibilities(id) ON DELETE CASCADE,
			cursor_json TEXT NOT NULL DEFAULT '{}',
			type TEXT NOT NULL,
			at INTEGER,
			schedule_json TEXT NOT NULL DEFAULT '',
			event TEXT NOT NULL DEFAULT '',
			filter_json TEXT NOT NULL DEFAULT '{}',
			active INTEGER NOT NULL DEFAULT 1,
			last_fired_at INTEGER
		)`,
		`CREATE INDEX IF NOT EXISTS idx_responsibility_triggers_resp ON responsibility_triggers(responsibility_id, active)`,
		`CREATE INDEX IF NOT EXISTS idx_responsibility_triggers_event ON responsibility_triggers(type, event, active)`,
		`CREATE TABLE IF NOT EXISTS responsibility_runs (
			id TEXT PRIMARY KEY,
			responsibility_id TEXT NOT NULL REFERENCES responsibilities(id) ON DELETE CASCADE,
			trigger_id TEXT NOT NULL DEFAULT '',
			started_at INTEGER NOT NULL,
			ended_at INTEGER,
			stop_reason TEXT NOT NULL DEFAULT '',
			result_json TEXT NOT NULL DEFAULT '',
			tool_calls INTEGER NOT NULL DEFAULT 0,
			rounds INTEGER NOT NULL DEFAULT 0,
			input_tokens INTEGER NOT NULL DEFAULT 0,
			output_tokens INTEGER NOT NULL DEFAULT 0,
			cost_usd REAL NOT NULL DEFAULT 0,
			error TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_responsibility_runs_resp ON responsibility_runs(responsibility_id, started_at DESC)`,
		`CREATE TABLE IF NOT EXISTS responsibility_events (
			id TEXT PRIMARY KEY,
			responsibility_id TEXT NOT NULL REFERENCES responsibilities(id) ON DELETE CASCADE,
			run_id TEXT NOT NULL DEFAULT '',
			type TEXT NOT NULL,
			payload_json TEXT NOT NULL DEFAULT '{}',
			dedupe_key TEXT NOT NULL UNIQUE,
			created_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_responsibility_events_resp ON responsibility_events(responsibility_id, created_at DESC)`,
		`CREATE TABLE IF NOT EXISTS responsibility_approvals (
			id TEXT PRIMARY KEY,
			responsibility_id TEXT NOT NULL REFERENCES responsibilities(id) ON DELETE CASCADE,
			run_id TEXT NOT NULL DEFAULT '',
			action_kind TEXT NOT NULL,
			payload_json TEXT NOT NULL DEFAULT '{}',
			payload_hash TEXT NOT NULL,
			summary TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'pending',
			action_id TEXT REFERENCES actions(id),
			expires_at INTEGER,
			resolved_at INTEGER,
			settled_at INTEGER
		)`,
		`CREATE INDEX IF NOT EXISTS idx_responsibility_approvals_resp ON responsibility_approvals(responsibility_id, status)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_resp_pending ON responsibility_approvals(responsibility_id) WHERE status='pending'`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_resp_running ON responsibility_runs(responsibility_id) WHERE ended_at IS NULL`,
	}
	return db.WithTx(func(tx *sql.Tx) error {
		for _, q := range statements {
			if _, err := tx.Exec(q); err != nil {
				return err
			}
		}
		var exists bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('artifacts') WHERE name='responsibility_id')`).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			if _, err := tx.Exec(`ALTER TABLE artifacts ADD COLUMN responsibility_id TEXT REFERENCES responsibilities(id) ON DELETE SET NULL`); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`CREATE INDEX IF NOT EXISTS idx_artifact_responsibility ON artifacts(responsibility_id,updated_at)`)
		return err
	})
}
