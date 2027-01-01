package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// takeOverLive asks a live agent run to stop and marks it for a take-over
// (HERO-224). The take-over cannot be queued now: a task has one live run
// at a time, and the session file reaches the owner's Claude folder only
// after the VM is down. So the hub queues it when the runner reports the
// run cleaned (see takeOverOnClean).
func (s *Runs) takeOverLive(ctx context.Context, prev *model.Run, profile, person string) error {
	if prev.TaskStop || prev.CancelRequested && !prev.TakeOverAfter {
		return errx.Conflict("this run is already stopping: take it over once it has ended")
	}
	// The runner must still be paired: its session goes with it otherwise.
	var probe model.Run
	if err := s.resumable(ctx, prev, &probe); err != nil {
		return err
	}
	set := bson.D{
		{Key: "takeOverAfter", Value: true},
		{Key: "takeOverBy", Value: person},
		{Key: "profile", Value: profile}, // the login the queued take-over will use
		{Key: "updatedAt", Value: s.timeFn()},
	}
	// A hosted session ends by itself after its turn, so it is not cut off in
	// the middle of one. A session that lost its agent has no turn to end.
	if !prev.CanHandOff() || prev.KeeperIssue != "" {
		set = append(set, bson.E{Key: "cancelRequested", Value: true})
	}
	ok, err := s.cfg.Runs.SetIfLive(ctx, tenant.MustGet(ctx), prev.ID, set)
	if err != nil {
		return err
	}
	if !ok {
		return errx.Conflict("this run has just ended: take it over again")
	}
	s.changed(prev) // "stopping for take-over" shows at once on open pages
	return nil
}

// takeOverOnClean queues the take-over of r once the runner is done with
// it (cleaned: the VM is down, the session is copied, the clone made safe).
// The agent is gone by now, so a take-over that does not come is said on the
// run. It is not returned: the runner's report itself succeeded.
func (s *Runs) takeOverOnClean(ctx context.Context, prevState string, r *model.Run) {
	if r.TaskStop || !r.TakeOverAfter || r.State != model.RunCleaned || prevState == model.RunCleaned {
		return
	}
	err := s.queueAfterClean(ctx, r)
	if err == nil {
		return
	}
	log := logctx.L(ctx, s.cfg.Log).With(zap.String("run", r.ID.Hex()))
	log.Warn("take over after the agent stopped", zap.Error(err))
	// The runner may have given up on this request; nobody asks a second time.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err = s.cfg.Runs.Set(ctx, r.TenantID, r.ID, bson.D{{Key: reasonField, Value: notTakenOver(err, r.Reason)}}); err != nil {
		log.Warn("say why a session was not taken over", zap.Error(err))
		return
	}
	s.changed(r)
}

// notTakenOver is the reason of a run whose take-over failed with err. The
// reason the run had, why its agent failed, stays readable behind it.
func notTakenOver(err error, had string) string {
	why := "something went wrong in iamhero, try Take over again"
	var refusal *errx.Error
	if errors.As(err, &refusal) && refusal.Kind() != errx.KindInternal {
		why = strings.TrimPrefix(refusal.Error(), model.NotTakenOver)
	}
	if had != "" {
		why += " · the run before: " + had
	}
	return model.NotTakenOver + why
}

func (s *Runs) queueAfterClean(ctx context.Context, r *model.Run) error {
	if r.CanHandOff() {
		// The turn may have taken hours: the machine is looked at again.
		if err := s.canOpenHandOff(ctx, r, r.TakeOverBy); err != nil {
			return err
		}
	}
	_, err := s.queueTakeOver(ctx, r.TaskID.Hex(), r, r.Profile, r.TakeOverBy)
	return err
}

// canOpenHandOff refuses the take-over of a hosted session by person where it
// could only open an empty one: see model.HandOffRefusal.
func (s *Runs) canOpenHandOff(ctx context.Context, r *model.Run, person string) error {
	if !model.IsLive(r.State) && !r.Hosted.Kept {
		return errx.Validation(model.NotTakenOver + "the conversation of this session was not kept on " + r.RunnerName + "; update the runner there so later sessions are kept")
	}
	return s.atPersonsComputer(ctx, r, person, model.NotTakenOver)
}

// atPersonsComputer refuses unless the machine that has r's conversation is
// the computer person works at now, and can open it. prefix starts the reason.
func (s *Runs) atPersonsComputer(ctx context.Context, r *model.Run, person, prefix string) error {
	if s.runners == nil {
		return errx.Internal("take over needs the list of machines")
	}
	machines, err := s.runners.FindActive(ctx)
	if err != nil {
		return err
	}
	no := model.HandOffRefusal(r, person, machines, s.timeFn())
	if no == nil {
		return nil
	}
	why := prefix + no.Why
	if no.Choice != "" {
		why += ". " + no.Choice + " in Settings → Runners"
	}
	return errx.Conflict(why)
}
