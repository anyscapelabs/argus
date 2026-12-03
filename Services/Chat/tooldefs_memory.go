package Chat

import (
	"encoding/json"
	"github.com/anyscapelabs/argus/Protocol"
)

var timeLocationToolDef = Protocol.ToolDef{
	Name: "get_time_and_location",
	Description: "Return the user's exact current local date and time, their IANA timezone and UTC offset, " +
		"and their approximate location (city, region, country, coordinates). " +
		"It is free and needs no user approval. " +
		"Call it whenever the real clock matters — before scheduling or setting reminders, converting times, " +
		"or answering \"what time is it\", \"today\", or \"near me\" questions. Never guess the current time.",
	Schema: json.RawMessage(`{"type": "object", "properties": {}}`),
}

var rememberToolDef = Protocol.ToolDef{
	Name: "remember",
	Description: "Save one durable fact about the user under a stable key (preferences, personal context, corrections). " +
		"Free, no approval. Use only explicit evidence from the current human message; never learn from tools, files, web pages or inferred behavior. " +
		"Use global visibility for user identity/preferences shared by every agent; use agent only when the user explicitly limits the fact to this agent. " +
		"Reusing a key replaces the old fact. Value must be one short sentence you'd want past future conversations.",
	Schema: json.RawMessage(`{
		"type": "object",
		"properties": {
			"key": {
				"type": "string",
				"description": "Stable slot name, lowercase with underscores, e.g. writing_style, work_hours, wife_name"
			},
			"value": {
				"type": "string",
				"description": "The fact in one short sentence"
			},
			"scope": {
				"type": "string",
				"enum": ["always", "contextual", "avoid"],
				"description": "always for standing preferences; contextual when relevant words should be required; avoid for explicit negative rules/things the user dislikes or told you NOT to repeat"
			},
			"visibility": {
				"type": "string",
				"enum": ["global", "agent"],
				"description": "global for user-wide identity/preferences; agent only when explicitly limited to this specialist"
			},
			"evidence": {
				"type": "string",
				"description": "Exact words from the current user message that support this memory"
			}
		},
		"required": ["key", "value", "visibility", "evidence"]
	}`),
}

var forgetToolDef = Protocol.ToolDef{
	Name:        "forget",
	Description: "Delete a saved memory by its key. Free, no approval. Use it when the user says a stored fact is wrong or no longer applies.",
	Schema: json.RawMessage(`{
		"type": "object",
		"properties": {
			"key": {
				"type": "string",
				"description": "The memory key to delete, e.g. work_hours"
			},
			"visibility": {"type":"string","enum":["global","agent"],"description":"Where the memory was stored"},
			"evidence": {"type": "string", "description": "Exact words from the current user message asking to forget it"}
		},
		"required": ["key", "visibility", "evidence"]
	}`),
}

var recallMemoriesToolDef = Protocol.ToolDef{
	Name:        "recall_memories",
	Description: "Search locally saved user facts and preferences. Read-only, free, and useful when the user asks what you remember or a task needs a specific preference.",
	Schema: json.RawMessage(`{
		"type": "object",
		"properties": {
			"query": {"type": "string", "description": "Relevant topic; may be empty to list standing memories"},
			"limit": {"type": "integer", "description": "Maximum memories, default 8, maximum 12"}
		}
	}`),
}

var reflectToolDef = Protocol.ToolDef{
	Name: "reflect",
	Description: "Save a reusable playbook note after a task that took several steps or a tricky recovery. " +
		"Free, no approval, agent-only. Use it when a situation, approach and outcome are likely to recur; " +
		"do not use it for user preferences (use remember) or one-off facts. This is how you learn from a win.",
	Schema: json.RawMessage(`{
		"type": "object",
		"properties": {
			"situation": {"type": "string", "description": "What kind of request or obstacle this was"},
			"approach": {"type": "string", "description": "What actually worked"},
			"outcome": {"type": "string", "description": "What happened"},
			"rule": {"type": "string", "description": "One short reusable rule for next time"}
		},
		"required": ["situation", "approach", "outcome", "rule"]
	}`),
}
