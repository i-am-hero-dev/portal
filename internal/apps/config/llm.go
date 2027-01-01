package config

// LLMConfig holds LLM provider settings.
type LLMConfig struct {
	Provider      string `env:"LLM_PROVIDER" default:"anthropic"`
	AnthropicKey  string `env:"ANTHROPIC_API_KEY"`
	OpenAIKey     string `env:"OPENAI_API_KEY"`
	StreamTimeout string `env:"LLM_STREAM_TIMEOUT" default:"60s"` // parsed as time.Duration
	// TierPredict starts a tier prediction for every new task of a project
	// with a confirmed repo (hub) and runs it (waiter, needs a key above).
	// Off by default: the owner turns it on once the predictions have been
	// compared with the labelled sample.
	TierPredict bool `env:"TIER_PREDICT_ENABLED" default:"false"`
	// TaskReview checks every task an agent creates in a project with a PRD
	// against that PRD before it can be claimed: the hub marks and locks the
	// task, the waiter runs the review (needs a key above). Off by default:
	// the owner turns it on after trying it.
	TaskReview bool `env:"TASK_REVIEW_ENABLED" default:"false"`
	// QuestionTriage sorts agents' questions to the owner before they reach
	// the inbox: the hub holds a new question back and the waiter asks a model
	// (needs AnthropicKey on both). Off by default, and it stays off until the
	// owner can see the returned questions: a wrong call would be invisible.
	QuestionTriage bool `env:"QUESTION_TRIAGE_ENABLED" default:"false"`
	// TierLabelsTenant is the tenant the committed tier labels (evals/) belong
	// to. Empty = the calibration page shows no label agreement for anyone: the
	// file names tasks by key, and keys repeat across tenants.
	TierLabelsTenant string `env:"TIER_LABELS_TENANT_ID"`
}

// QuestionTriageOn reports whether questions are sorted. Hub and waiter ask
// the same way, so the hub never holds back a question nobody would sort.
func (c *LLMConfig) QuestionTriageOn() bool { return c.QuestionTriage && c.AnthropicKey != "" }
