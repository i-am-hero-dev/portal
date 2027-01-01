package model

// AnswerFacts are the fields of an answer of iamhero's own tools that the log of
// a run shows. Of an answer that is too long to be
// stored only they are kept, whatever tool gave it.
type AnswerFacts struct {
	Task struct {
		Key string `json:"key"`
	} `json:"task,omitzero"`
	Assignment struct {
		SessionName string `json:"session_name"`
	} `json:"assignment,omitzero"`
	Mark struct {
		Kind   string `json:"kind"`
		SHA    string `json:"sha"`
		Reason string `json:"reason"`
	} `json:"mark,omitzero"`
}
