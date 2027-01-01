package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// Resume queues a hands-on run that continues the Claude session of an
// earlier hands-on run of the task, pinned to the runner that ran it: the
// session file is on that machine only (HERO-159). A hosted session opened by
// hand has the same conditions as its take-over. ownPage: the request came
// from a button on our own page.
func (s *Runs) Resume(ctx context.Context, taskID, runID string, ownPage bool) (*model.Run, error) {
	id, err := bson.ObjectIDFromHex(runID)
	if err != nil {
		return nil, runner.ErrRunNotFound
	}
	// The task lookup applies the caller's area scope; Runs.Get filters by
	// tenant only, so without it a limited caller could reach any run (HERO-349).
	if _, err = s.cfg.Tasks.GetByID(ctx, taskID); err != nil {
		return nil, err
	}
	prev, err := s.cfg.Runs.Get(ctx, tenant.MustGet(ctx), id)
	if err != nil {
		return nil, err
	}
	if err = requireRunOwner(ctx, prev); err != nil {
		return nil, err
	}
	if prev.TaskID.Hex() != taskID || prev.Mode != model.ModeHandsOn || prev.SessionID == "" || prev.RunnerID == nil {
		return nil, errx.Validation("only a hands-on run with a session can be resumed")
	}
	if model.IsLive(prev.State) {
		return nil, errx.Conflict("this run is still going: open it in herdr instead")
	}
	person := ""
	if prev.OpensHandOff() {
		if person, err = webPerson(ctx); err != nil {
			return nil, err
		}
		if !ownPage {
			return nil, errx.Forbidden("open the page in iamhero to do this")
		}
		if err = s.atPersonsComputer(ctx, prev, person, "not resumed: "); err != nil {
			return nil, err
		}
	}
	var window model.Run
	if err := s.resumable(ctx, prev, &window); err != nil {
		return nil, err
	}
	return s.queue(ctx, taskID, model.ModeHandsOn, func(r *model.Run) {
		r.TakeOverBy = person
		r.ResumeSession, r.PinnedRunnerID = prev.SessionID, prev.RunnerID
		r.ClaimFrom, r.ClaimTo = window.ClaimFrom, window.ClaimTo
		// The session lives in prev's folders: the same repos, also when they
		// came from the project's default repo (HERO-183 review: a resume
		// skips the default, so it fell back to scratch and --resume found no
		// session). A resume of a take-over stays one (HERO-206 review).
		r.Repos, r.RepoFromDefault = prev.Repos, prev.RepoFromDefault
		if prev.TakeOver {
			r.TakeOver = true
		}
		// The session file lives in the login's folder it started on: the
		// same login, or --resume would not find it.
		r.Profile = prev.Profile
		r.Start = prev.Start                     // the session is filed under its folder
		r.DangerChoice.Value = model.DangerNever // on the bare machine the judge or a person answers
	})
}

// TakeOver queues a hands-on run that continues an auto run's agent session
// by hand (HERO-206): herdr opens the owner's own claude with --resume in
// the run's clone folder, on the runner that has them. A live agent run
// is stopped first and taken over once it is cleaned (HERO-224).
func (s *Runs) TakeOver(ctx context.Context, taskID, runID, profile, profileRunner string) (*model.Run, error) {
	// It opens a terminal on a person's computer: never for a token.
	person, err := webPerson(ctx)
	if err != nil {
		return nil, err
	}
	id, err := bson.ObjectIDFromHex(runID)
	if err != nil {
		return nil, runner.ErrRunNotFound
	}
	// The task lookup applies the caller's area scope; Runs.Get filters by
	// tenant only, so without it a limited caller could reach any run (HERO-349).
	if _, err = s.cfg.Tasks.GetByID(ctx, taskID); err != nil {
		return nil, err
	}
	prev, err := s.cfg.Runs.Get(ctx, tenant.MustGet(ctx), id)
	if err != nil {
		return nil, err
	}
	if err = requireRunOwner(ctx, prev); err != nil {
		return nil, err
	}
	if prev.TaskID.Hex() != taskID || prev.Mode != model.ModeAuto || prev.SessionID == "" || prev.RunnerID == nil {
		return nil, errx.Validation("only an agent run with a session can be taken over")
	}
	if prev.CanHandOff() {
		if err = s.canOpenHandOff(ctx, prev, person); err != nil {
			return nil, err
		}
	} else if len(prev.Repos) == 0 {
		return nil, errx.Validation("an agent run without a repository has no folder left to take over")
	}
	if profile != "" && !model.ProfileNameRe.MatchString(profile) {
		return nil, errx.Validation("that is not a Claude profile name")
	}
	// A login belongs to a machine, and the session is on the machine of the
	// agent run: a login of another machine cannot take it over.
	if profile != "" && profileRunner != prev.RunnerID.Hex() {
		return nil, errx.Validation("not started: that login belongs to another machine than the one that ran the agent")
	}
	if model.IsLive(prev.State) {
		return prev, s.takeOverLive(ctx, prev, profile, person)
	}
	return s.queueTakeOver(ctx, taskID, prev, profile, person)
}

// queueTakeOver queues the hands-on run that opens prev's session by hand.
func (s *Runs) queueTakeOver(ctx context.Context, taskID string, prev *model.Run, profile, person string) (*model.Run, error) {
	var window model.Run
	if err := s.resumable(ctx, prev, &window); err != nil {
		return nil, err
	}
	return s.queue(ctx, taskID, model.ModeHandsOn, func(r *model.Run) {
		r.ClaimFrom, r.ClaimTo = window.ClaimFrom, window.ClaimTo
		// The repos of the agent run, not the task's tags now: a tag
		// removed since must not open runs/ itself (HERO-206 review).
		r.ResumeSession, r.PinnedRunnerID, r.TakeOver, r.Repos = prev.SessionID, prev.RunnerID, true, prev.Repos
		r.Profile = profile
		r.DangerChoice.Value = model.DangerNever // on the bare machine the judge or a person answers
		r.RepoFromDefault = prev.RepoFromDefault // re-checked at lease like any default (HERO-183)
		if prev.CanHandOff() {
			if !prev.WorkedInCopy() {
				r.Repos, r.RepoFromDefault = nil, false // its scratch folder
			}
			r.TakeOverBy = person
		}
	})
}
