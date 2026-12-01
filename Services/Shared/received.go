package Shared

// A received message has already been committed to the visible transcript.
// Streaming, tool rounds, and updates to existing cards are not arrivals.
type ReceivedMessage struct {
	AgentID string `json:"agent_id"`
	MessageID string `json:"message_id"`
	Category string `json:"category"`
	Received bool `json:"received"`
	Quiet bool `json:"quiet,omitempty"`
}

const (
	ReplyArrival = "reply"
	TaskArrival = "task"
	ResponsibilityArrival = "responsibility"
	BriefingArrival = "briefing"
	EventNotificationOpen = "notification:open"
)

func (c *Core) MessageReceived(agent, id, category string, quiet bool) {
	c.EmitEvent(EventChatMessage, ReceivedMessage{AgentID:agent,MessageID:id,Category:category,Received:true,Quiet:quiet})
}
