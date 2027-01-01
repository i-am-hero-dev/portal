package service

import (
	"context"
	"errors"
	"regexp"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/secretmark"
)

// sessionIDRe is a Claude session id (a uuid, made by the runner).
var sessionIDRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// maxStep caps the step text a runner reports.
const maxStep = 200

// maxVerdictCode caps the code of a review's verdict; a runner sends a few digits.
const maxVerdictCode = 64

// reportTries is how often a report is judged again when another one moved the run.
const reportTries = 5

// Report applies a runner's heartbeat or event to its own run. Reports can
// overlap, as one that is late can meet the next: each is judged on
// the state that it then changes, so a late "running" never undoes an "exited".
// A numbered report that is a copy, or older than one already applied, changes
// nothing and gets the state of now.
func (s *Runs) Report(ctx context.Context, rn *model.Runner, runID string, rep *runner.Report) (r *model.Run, err error) {
	var first *model.Run
	for range reportTries {
		once := *rep // judging a report fills in more of it
		if r, err = s.reportOnce(ctx, rn, runID, &once, first); !errors.Is(err, runner.ErrRunMoved) {
			return r, err
		}
		if first == nil {
			first = r
		}
	}
	return nil, err
}

// reportOnce judges the report on the run as it is now. first is the run as the
// report found it, nil on the first try. With ErrRunMoved it returns the run it
// judged on.
func (s *Runs) reportOnce(ctx context.Context, rn *model.Runner, runID string, rep *runner.Report, first *model.Run) (*model.Run, error) {
	id, err := bson.ObjectIDFromHex(runID)
	if err != nil {
		return nil, runner.ErrRunNotFound
	}
	// A session id becomes `--resume <id>` and a file name on the runner:
	// only a uuid.
	if !slices.Contains(model.RunnerStates, rep.State) || (rep.SessionID != "" && !sessionIDRe.MatchString(rep.SessionID)) || len(rep.Folder) > 500 || len(rep.Error) > 300 || len(rep.Step) > maxStep || len(rep.VerdictCode) > maxVerdictCode || !model.ValidSteps(rep.Steps) || !model.ValidReviewFiles(rep.ReviewFiles) || rep.Number < 0 {
		return nil, runner.ErrBadRunReport
	}
	prev, err := s.cfg.Runs.Get(ctx, rn.TenantID, id)
	if err != nil {
		return nil, err
	}
	if prev.RunnerID == nil || *prev.RunnerID != rn.ID {
		return nil, runner.ErrRunNotFound
	}
	// A copy of the report that ended the run, and with it the runner's lease.
	if rep.Number > 0 && rep.Number == prev.LastReport && model.AgentDone(prev.State) {
		s.revokeToken(ctx, prev) // the hub may have stopped right after the write
		return prev, nil
	}
	// The run moved while this report was judged, so the state it has now is of a
	// later one: between running and waiting that one counts. The number of a
	// report tells it better.
	if rep.Number == 0 && first != nil && model.StateRank(rep.State) == model.StateRank(prev.State) {
		rep.State = prev.State
	}
	// A lost terminal ACK may be replayed even after the heartbeat deadline.
	// Return the existing verdict without renewing or changing anything.
	if epoch, ok := proto.LeaseEpoch(ctx); ok && epoch > 0 && epoch == prev.LeaseEpoch && prev.State == model.RunFailed && prev.KeeperSession && rep.KeeperSession && rep.State == model.RunPreparing && prev.KeeperIssue != "" && (rep.SessionID == "" || rep.SessionID == prev.SessionID) {
		return prev, nil
	}
	// A returning machine can release the reserved offline slot only for
	// its immediately preceding epoch. Never apply the stale report itself.
	if prev.TaskStop && prev.State == model.RunOffline && rep.State == model.RunPreparing && rep.KeeperSession {
		if epoch, ok := proto.LeaseEpoch(ctx); ok && epoch > 0 && epoch+1 == prev.LeaseEpoch {
			if err = s.stopOffline(ctx, prev); err != nil {
				return nil, err
			}
		}
		return nil, runner.ErrStaleEpoch
	}
	if err = runner.CheckLease(ctx, prev); err != nil {
		return nil, err
	}
	if rep.Number > 0 && rep.Number <= prev.LastReport {
		return prev, nil
	}
	// The loss it tells of was retried meanwhile: the session has its agent again.
	if first != nil && rep.KeeperIssue != "" && prev.KeeperRetries != first.KeeperRetries {
		return prev, nil
	}
	if rep.KeeperSession && prev.LeaseEpoch == 0 || rep.Past != nil && !rep.Past.Valid() {
		return nil, runner.ErrBadRunReport
	}
	// Only a hands-on run is ever "waiting for you" (herdr sees the
	// question): a test or auto run reporting it is a broken runner.
	if rep.State == model.RunWaiting && prev.Mode != model.ModeHandsOn {
		return nil, runner.ErrBadRunReport
	}
	if rep.KeeperIssue != "" {
		if rep.KeeperIssue == model.KeeperExpired || !prev.KeeperSession || !rep.KeeperSession || prev.SessionID == "" || rep.SessionID != prev.SessionID || prev.CancelRequested || prev.State == model.RunExited || rep.State != model.RunPreparing || model.RecoveryReason(rep.KeeperIssue) == "" {
			return nil, runner.ErrBadRunReport
		}
		if prev.KeeperIssue == model.KeeperBlocked && rep.KeeperIssue == model.KeeperLost {
			rep.KeeperIssue = prev.KeeperIssue
		}
		if rep.KeeperIssue == model.KeeperMissing || rep.KeeperIssue == model.KeeperFailed || rep.KeeperIssue == model.CodexLost {
			rep.State = model.RunFailed
		}
		rep.Error = model.RecoveryReason(rep.KeeperIssue)
	}
	rep.Error = secretmark.Mask(rep.Error, prev.SecretMarks)
	now := s.timeFn()
	set := bson.D{{Key: "state", Value: rep.State}, {Key: "updatedAt", Value: now}, {Key: "lastBeatAt", Value: now}, {Key: "confirmed", Value: true}}
	if rep.Number > 0 {
		set = append(set, bson.E{Key: model.LastReportField, Value: rep.Number})
	}
	if rep.State == model.RunFailed {
		set = append(set, bson.E{Key: model.KeeperNoticeField, Value: true})
	}
	if rep.KeeperSession {
		set = append(set, bson.E{Key: "keeperSession", Value: true})
	}
	// Forward only: a late beat (a slow "running" arriving after "exited")
	// must not move the run back. The beat still counts as a heartbeat, the
	// state stays and the reply tells the runner where the run really is.
	if rep.State != model.RunFailed && model.StateRank(rep.State) < model.StateRank(prev.State) {
		set = slices.DeleteFunc(set, func(e bson.E) bool { return e.Key == "state" })
	}
	if prev.State == model.RunPreparing && rep.State == model.RunRunning {
		set = append(set, bson.E{Key: model.RunningAtField, Value: now})
	}
	// A new waiting transition (not a repeated waiting heartbeat) stamps
	// waitingAt: it is the key of the one push per transition.
	if rep.State == model.RunWaiting && prev.State != model.RunWaiting {
		set = append(set, bson.E{Key: "waitingAt", Value: now})
	}
	if rep.KeeperIssue != "" {
		set = append(set, bson.E{Key: "keeperIssue", Value: rep.KeeperIssue})
		if prev.KeeperIssue == "" { // the runner says it again with each heartbeat
			set = append(set, bson.E{Key: model.LostAtField, Value: now})
		}
	}
	if prev.TakeOver && (rep.State == model.RunRunning || rep.State == model.RunWaiting) {
		set = append(set, bson.E{Key: "openedByHand", Value: true})
	}
	if rep.SessionID != "" {
		set = append(set, bson.E{Key: "sessionID", Value: rep.SessionID})
	}
	if rep.VerdictCode != "" && prev.CommitReview != nil {
		set = append(set, bson.E{Key: model.VerdictCodeField, Value: rep.VerdictCode})
	}
	if rep.State == model.RunCleaned && rep.Folder != "" && prev.CanHandOff() {
		set = append(set, bson.E{Key: model.KeptField, Value: true})
	}
	if rep.Folder != "" {
		set = append(set, bson.E{Key: "folder", Value: rep.Folder})
	}
	if rep.ExitCode != nil {
		set = append(set, bson.E{Key: "exitCode", Value: *rep.ExitCode})
	}
	if rep.Error != "" {
		set = append(set, bson.E{Key: reasonField, Value: rep.Error})
	}
	if rep.Past != nil && prev.CommitReview != nil {
		set = append(set, bson.E{Key: model.PastField, Value: rep.Past})
	}
	if rep.Step != "" {
		set = append(set, bson.E{Key: "step", Value: rep.Step})
	}
	if len(rep.Steps) > 0 {
		set = append(set, bson.E{Key: "steps", Value: rep.Steps})
	}
	limit, err := s.limitChange(ctx, prev, rep, now)
	if err != nil {
		return nil, err
	}
	set = append(append(endTimedOut(prev, rep, set), limit...), reviewFiles(prev, rep)...)
	r, err := s.cfg.Runs.ReportByRunner(ctx, prev, rn.ID, set)
	if errors.Is(err, runner.ErrRunMoved) {
		return prev, err
	}
	if err != nil {
		return nil, err
	}
	// The agent is done once the run exited: its MCP token goes then. An agent run
	// ends after agentMaxTime (60 min) on the runner, long before the token's day;
	// only a wait for a usage limit takes longer.
	if model.AgentDone(r.State) {
		s.revokeToken(ctx, r)
	}
	s.keepDuringLimit(ctx, r, now)
	s.loginWorks(ctx, prev, r)
	// Only a state change wakes the workflow; a plain heartbeat just moves
	// lastBeatAt, which the workflow reads on its next check.
	if prev.State != r.State || prev.KeeperIssue != r.KeeperIssue {
		s.signal(ctx, r)
	} else if len(limit) > 0 {
		s.changed(r)
	}
	s.takeOverOnClean(ctx, prev.State, r)
	return r, nil
}
