package Chat

import (
	"encoding/json"

	"github.com/anyscapelabs/argus/Protocol"
)

var reactToMessageToolDef = Protocol.ToolDef{
	Name: "react_to_message",
	Description: "Acknowledge the user's current message with one fitting emoji instead of writing a reply. " +
		"Use only when the message genuinely needs no answer or work: thanks, a confirmation, a quick joke, or an emotional acknowledgement. " +
		"React to the message you are currently answering; no message id is needed. " +
		"Never use this to avoid a task, a question, a decision, or bad news, and never in scheduled or teammate runs.",
	Schema: json.RawMessage(`{
		"type": "object",
		"properties": {
			"emoji": {"type": "string", "description": "One short emoji, e.g. 👍 😂 ❤️ 🙌"}
		},
		"required": ["emoji"]
	}`),
}
