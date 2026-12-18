package service

import (
	"context"
	"regexp"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
)

// sessionIDRe is a Claude session id (a uuid, made by the runner).
var sessionIDRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// Report applies a runner's heartbeat or event to its own run.
// maxStep caps the step text a runner reports.
const maxStep = 200

func (s *Runs) Report(ctx context.Context, rn *model.Runner, runID string, rep *runner.Report) (*model.Run, error) {
	id, err := bson.ObjectIDFromHex(runID)
	if err != nil {
		return nil, runner.ErrRunNotFound
	}
	// A session id becomes `--resume <id>` and a file name on the runner:
	// only a uuid (HERO-159 review).
	if !slices.Contains(model.RunnerStates, rep.State) || (rep.SessionID != "" && !sessionIDRe.MatchString(rep.SessionID)) || len(rep.Folder) > 500 || len(rep.Error) > 300 || len(rep.Step) > maxStep || !model.ValidSteps(rep.Steps) {
		return nil, runner.ErrBadRunReport
	}
	prev, err := s.cfg.Runs.Get(ctx, rn.TenantID, id)
	if err != nil {
		return nil, err
	}
	// Only a hands-on run is ever "waiting for you" (herdr sees the
	// question): a test or auto run reporting it is a broken runner.
	if rep.State == model.RunWaiting && prev.Mode != model.ModeHandsOn {
		return nil, runner.ErrBadRunReport
	}
	now := s.timeFn()
	set := bson.D{{Key: "state", Value: rep.State}, {Key: "updatedAt", Value: now}, {Key: "lastBeatAt", Value: now}, {Key: "confirmed", Value: true}}
	// Forward only: a late beat (a slow "running" arriving after "exited")
	// must not move the run back. The beat still counts as a heartbeat, the
	// state stays and the reply tells the runner where the run really is.
	if model.StateRank(rep.State) < model.StateRank(prev.State) {
		set = slices.DeleteFunc(set, func(e bson.E) bool { return e.Key == "state" })
	}
	// A new waiting transition (not a repeated waiting heartbeat) stamps
	// waitingAt: it is the key of the one push per transition (HERO-235).
	if rep.State == model.RunWaiting && prev.State != model.RunWaiting {
		set = append(set, bson.E{Key: "waitingAt", Value: now})
	}
	if rep.SessionID != "" {
		set = append(set, bson.E{Key: "sessionID", Value: rep.SessionID})
	}
	if rep.Folder != "" {
		set = append(set, bson.E{Key: "folder", Value: rep.Folder})
	}
	if rep.ExitCode != nil {
		set = append(set, bson.E{Key: "exitCode", Value: *rep.ExitCode})
	}
	if rep.Error != "" {
		set = append(set, bson.E{Key: "reason", Value: rep.Error})
	}
	if rep.Step != "" {
		set = append(set, bson.E{Key: "step", Value: rep.Step})
	}
	if len(rep.Steps) > 0 {
		set = append(set, bson.E{Key: "steps", Value: rep.Steps})
	}
	r, err := s.cfg.Runs.UpdateByRunner(ctx, rn.TenantID, id, rn.ID, set)
	if err != nil {
		return nil, err
	}
	// The agent is done once the run exited: its MCP token goes then. No
	// refresh: an agent run ends after agentMaxTime (60 min) on the runner,
	// long before the token's day (HERO-165 review: a refresh would need a
	// new gateway mid-run, and nothing used it).
	if r.State == model.RunExited || r.State == model.RunCleaned {
		s.revokeToken(ctx, r)
	}
	// Only a state change wakes the workflow; a plain heartbeat just moves
	// lastBeatAt, which the workflow reads on its next check.
	if prev.State != r.State {
		s.signal(ctx, r)
	}
	s.takeOverOnClean(ctx, prev.State, r)
	return r, nil
}
