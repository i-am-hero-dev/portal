// Package protocol is the wire format between the hub and the assistant
// runner (cmd/assistant-runner, running in its own container). The hub
// POSTs a RunRequest to /run; the runner answers with newline-delimited
// JSON Events until a "done" or "error" event.
package protocol

// RunRequest asks the runner for one assistant turn.
type RunRequest struct {
	Prompt       string `json:"prompt"`
	SystemPrompt string `json:"system_prompt,omitempty"`
	// Resume continues an earlier session (claude --resume).
	Resume string `json:"resume,omitempty"`
	Model  string `json:"model,omitempty"`
	// MaxBudgetUSD caps this turn's spend (claude --max-budget-usd).
	MaxBudgetUSD string `json:"max_budget_usd,omitempty"`
	// MCPURL / MCPToken: the iamhero MCP endpoint and a short-lived token
	// of the signed-in user; the assistant acts only through it.
	MCPURL   string `json:"mcp_url"`
	MCPToken string `json:"mcp_token"`
	// Files are what the user attached to this message (HERO-126). The
	// runner writes them into the turn's folder and tells the model to
	// open them with Read, which shows images and PDFs to the model.
	Files []File `json:"files,omitempty"`
}

// File is one attachment of a turn; Data is base64 in JSON.
type File struct {
	Name string `json:"name"`
	Data []byte `json:"data"`
}

// MaxRequestBytes bounds one RunRequest on the wire: the hub accepts at
// most 5 MB of files per message, base64 adds a third, plus the prompts.
const MaxRequestBytes = 8 << 20

// Event types.
const (
	EventText  = "text"  // a piece of the assistant's answer
	EventTool  = "tool"  // the assistant called a tool
	EventDone  = "done"  // finished; SessionID and CostUSD set
	EventError = "error" // failed; Message set
)

// Event is one line of the runner's answer stream.
type Event struct {
	Type      string  `json:"type"`
	Text      string  `json:"text,omitempty"`
	Tool      string  `json:"tool,omitempty"`  // e.g. create_task (mcp__iamhero__ prefix stripped)
	Input     string  `json:"input,omitempty"` // tool input JSON, truncated
	SessionID string  `json:"session_id,omitempty"`
	CostUSD   float64 `json:"cost_usd,omitempty"`
	Message   string  `json:"message,omitempty"`
}
