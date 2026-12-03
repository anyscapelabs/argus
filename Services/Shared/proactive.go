package Shared

// ProactiveView is the frontend's shape for one propose-first card. It carries
// no payload details: the user sees what will happen, and the backend owns how.
type ProactiveView struct {
	ID         string  `json:"id"`
	AgentID    string  `json:"agent_id"`
	Kind       string  `json:"kind"`
	Title      string  `json:"title"`
	Detail     string  `json:"detail"`
	Status     string  `json:"status"`
	Confidence float64 `json:"confidence"`
	CreatedAt  int64   `json:"created_at"`
}

type ProactiveListResult struct {
	Actions []ProactiveView `json:"actions,omitempty"`
	Error   *ActionError    `json:"error,omitempty"`
}
