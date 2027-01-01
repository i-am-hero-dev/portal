package proto

// PathHandoverFmt: POST a Handover → the hub moves the run's task to review,
// after the runner delivered the branch.
const PathHandoverFmt = "/api/runner/v1/runs/%s/handover"

// Handover says what a run leaves besides its report. Zero: its commits are
// delivered.
type Handover struct {
	// NoCommits: the result is what the agent reported on the task, and the
	// files that were attached. Without a report the task is not handed over.
	NoCommits bool `json:"noCommits,omitempty"`
}

// Delivery is the outcome for one repo of a run.
type Delivery struct {
	Repo     string `json:"repo"`
	Branch   string `json:"branch"`
	By       string `json:"by,omitempty"`
	PRURL    string `json:"prURL,omitempty"`
	PRNumber int    `json:"prNumber,omitempty"`
	NeedsPR  string `json:"needsPR,omitempty"`
}
