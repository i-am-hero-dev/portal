package mcpserver

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// RunView is the newest agent run of a task, as get_task shows it
// (HERO-160): enough to tell whether an agent is on it and where. Never
// secrets (no token, no endpoint).
type RunView struct {
	State     string   `json:"state"`
	Mode      string   `json:"mode"`
	Machine   string   `json:"machine,omitempty"`
	SessionID string   `json:"session_id,omitempty"`
	Reason    string   `json:"reason,omitempty"`
	PRs       []string `json:"prs,omitempty"`
	NeedsPR   []string `json:"needs_pr,omitempty"`
	UpdatedAt string   `json:"updated_at"`
	Waits     string   `json:"waits,omitempty" jsonschema:"the agent stopped at the usage limit of its login and goes on by itself at this time; nobody has to do anything"`
}

// Runs reads the newest run of a task; optional (get_task "run").
type Runs interface {
	LatestRun(ctx context.Context, taskID bson.ObjectID) (*RunView, error)
}

// latestRun is the run view for get_task, nil when there is none or the
// runner part is not wired. A failure only drops the field: the task is
// still returned.
func (s *Server) latestRun(ctx context.Context, taskID string) *RunView {
	if s.cfg.Runs == nil {
		return nil
	}
	id, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil
	}
	v, err := s.cfg.Runs.LatestRun(ctx, id)
	if err != nil {
		return nil
	}
	return v
}
