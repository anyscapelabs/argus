package Storage

import (
	"database/sql"
	"fmt"
	"os"

	"github.com/anyscapelabs/argus/Keyring"
)

// accountTables lists every local table whose rows belong to whichever
// account was paired when they were written. A different account pairing on
// this install must not see the previous tenant's rows (chats, memories,
// artifacts, permissions), so `PurgeAccountTables` wipes them by identity
// change, never on a plain sign-out.
var accountTables = []string{
	"briefing_items", "daily_briefings",
	"responsibility_approvals", "responsibility_events", "responsibility_runs", "responsibility_triggers",
	"action_receipts", "action_reconciliations", "actions",
	"message_reactions",
	"attachments",
	"artifact_versions",
	"artifacts",
	"model_requests",
	"messages",
	"conversation_summaries",
	"memory_exposures",
	"memory_avoid_rules",
	"memory_items",
	"user_memories",
	"learned_tool_lessons",
	"learned_run_guardrails",
	"learned_recoveries",
	"learned_routines",
	"observations",
	"proactive_actions",
	"agent_skills",
	"agent_messages",
	"agent_run_metrics",
	"agent_connections",
	"mcp_connections",
	"scheduled_runs",
	"scheduled_tasks",
	"permission_notices",
	"permission_grants",
	"provider_selected_models",
	"model_slots",
	"custom_models",
	"seq_counters",
	"agent_profiles",
	"responsibilities",
}

// PurgeAccountTables deletes every account-scoped row and the entitlement
// cache. Attachment bytes under data_path are unlinked first; tables missing
// on older schemas are skipped. A partial purge still beats a leak — the
// caller retries on the next entitlements proof.
func (db *DB) PurgeAccountTables() error {
	paths, err := db.attachmentPaths()
	if err == nil {
		for _, p := range paths {
			_ = os.Remove(p)
		}
	}
	if rows, queryErr := db.conn.Query(`SELECT server_id, id FROM mcp_connections`); queryErr == nil {
		servers := map[string]bool{}
		for rows.Next() {
			var serverID, connectionID string
			if rows.Scan(&serverID, &connectionID) == nil {
				servers[serverID] = true
				_ = Keyring.DeleteSecret("mcp/" + serverID + "/" + connectionID + "/session")
			}
		}
		_ = rows.Close()
		for serverID := range servers {
			_ = Keyring.DeleteSecret("mcp/" + serverID + "/session")
		}
	}
	tx, err := db.conn.Begin()
	if err != nil {
		return fmt.Errorf("storage: account purge begin failed: %w", err)
	}
	for _, table := range accountTables {
		if _, err := tx.Exec("DELETE FROM " + table); err != nil {
			// An older schema may not have the table yet; keep going.
			continue
		}
	}
	if _, err := tx.Exec(`INSERT INTO agent_profiles
		(id, avatar, agent_name, model_ref, system_prompt, updated_at, handle, role, role_instructions)
		VALUES ('default', ?, 'Argus', NULL, '', ?, 'argus', '', '')`, DefaultAgentAvatar, nowRFC3339()); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("storage: account purge default agent failed: %w", err)
	}
	if _, err := tx.Exec(`INSERT INTO agent_profiles
		(id, avatar, agent_name, model_ref, system_prompt, updated_at, handle, role, role_instructions)
		VALUES (?, '', '', NULL, '', ?, '', '', '')`, GlobalMemoryAgentID, nowRFC3339()); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("storage: account purge memory owner failed: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM app_settings WHERE key GLOB 'briefing.*' OR key GLOB 'composio.*'`); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.Exec("DELETE FROM account_entitlements"); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("storage: account purge entitlements failed: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("storage: account purge commit failed: %w", err)
	}
	return nil
}

func (db *DB) attachmentPaths() ([]string, error) {
	rows, err := db.conn.Query("SELECT data_path FROM attachments")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var path sql.NullString
		if err := rows.Scan(&path); err != nil {
			return nil, err
		}
		if path.Valid && path.String != "" {
			out = append(out, path.String)
		}
	}
	return out, rows.Err()
}
