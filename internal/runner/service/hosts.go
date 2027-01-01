package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
)

const pickMachine = "choose one as the project's default machine in Settings → Runners"

// Hosts picks the machine for a hosted Claude session that no person starts.
// All fields but Logins are required.
type Hosts struct {
	Logins   *ClaudeLogins // nil: usage limits are not looked at
	Runners  ActiveRunners
	Defaults interface {
		ForProject(ctx context.Context, projectID bson.ObjectID) (*model.RunDefault, error)
	}
}

// pick returns the project's default machine of the caller; without one, the
// only machine of theirs that can. can says what the machine lacks, "" for
// nothing. It may be offline: the run
// then waits for it as long as any queued run does.
func (h Hosts) pick(ctx context.Context, projectID bson.ObjectID, can func(*model.Runner) string) (*model.Runner, error) {
	active, err := h.Runners.FindActive(ctx)
	if err != nil {
		return nil, fmt.Errorf("list runners: %w", err)
	}
	d, err := h.Defaults.ForProject(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("project default machine: %w", err)
	}
	var found *model.Runner
	lacks := "no paired machine hosts sessions"
	for _, rn := range active {
		if d != nil && d.RunnerID != nil && *d.RunnerID != rn.ID {
			continue
		}
		if why := can(rn); why != "" {
			lacks = why
			continue
		}
		if found != nil {
			return nil, errx.Conflict("several machines host sessions: " + pickMachine)
		}
		found = rn
	}
	if found == nil {
		return nil, errx.Conflict(lacks + ": " + pickMachine)
	}
	return found, nil
}

func hostsSessions(rn *model.Runner) string {
	if rn.HasPipeline(model.SessionPipeline) {
		return ""
	}
	return rn.Name + " does not host sessions"
}

func hostsOrchestrators(rn *model.Runner) string {
	if why := hostsSessions(rn); why != "" || rn.Status.Orchestrates {
		return why
	}
	return "the runner on " + rn.Name + " is too old for an orchestrator, update it"
}
