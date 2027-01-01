package runnercli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// The setup of a repo's recipe runs before the agent, so with an open conflict
// it runs on a tree with conflict markers and can fail on them. The agent that
// has to solve the conflict then starts without the recipe: otherwise every
// round would end at the same setup, and the conflict would wait for a person.

// unservedWhy ends an auto run that had only the conflict to solve. Its work is
// not verified, so it is neither pushed nor handed over.
const unservedWhy = "the recipe's setup failed on a merge conflict with the default branch, so this run was only for the conflict; nothing is verified or delivered yet: run it again"

// recipesOrMerge is prepareRecipes for a run with an agent. unserved: the setup
// failed while a merge of the default branch is open, what it had started is
// down again, and the agent starts without the recipe.
func (l *Loop) recipesOrMerge(ctx, rctx context.Context, r *proto.Run, ws *Workspace, f Folders, report func(string, *int) (*proto.ReportReply, error), log *zap.Logger) (rcs []*Recipe, vals map[string]string, teardown func(), unserved bool, why string) {
	rcs, vals, teardown, why = l.prepareRecipes(ctx, rctx, r, ws, f, report, log)
	unserved = strings.HasPrefix(why, setupFailed) && ctx.Err() == nil && r.Mode != model.ModeTest && startsRound(r) && ws.mergeOpen(ctx, f)
	if err := ws.markUnserved(f, unserved); err != nil {
		return rcs, vals, teardown, false, trimReason("could not prepare: " + err.Error())
	}
	if !unserved {
		return rcs, vals, teardown, false, why
	}
	log.Warn("the setup failed on a tree with a merge conflict; the agent starts without the recipe", zap.String("why", why))
	if r.Mode != model.ModeAuto {
		return nil, nil, l.stopNow(rctx, r, rcs, vals, log), true, ""
	}
	teardown()
	// Services that could not be stopped are marked as those of a run that is
	// over, and a later try would take this one's cache with them. So the mark
	// goes, and they are tried again when the run ends.
	mark := filepath.Join(recipesDir(l.Cfg.DataDir, r.ID), failedTeardown)
	if err := os.Remove(mark); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil, false, trimReason("could not prepare: " + err.Error())
	}
	return nil, nil, func() { l.tearDownLeft(r.ID, log) }, true, ""
}

// stopNow stops the services of a run that has no record of them on disk, and
// returns what to do when it ends: once more for those that could not be stopped,
// and then the snapshots with the hooks go.
func (l *Loop) stopNow(rctx context.Context, r *proto.Run, rcs []*Recipe, vals map[string]string, log *zap.Logger) (end func()) {
	var left []*Recipe
	for _, rc := range rcs {
		if err := stopServices(rctx, []*Recipe{rc}, r, vals); err != nil {
			log.Warn("teardown, tried again when the run ends", zap.String("repo", rc.Repo), zap.Error(err))
			left = append(left, rc)
		}
	}
	return func() {
		if err := tearDown(rctx, l.Cfg.DataDir, left, r, vals); err != nil {
			log.Warn("teardown", zap.Error(err))
		}
	}
}

// tearDownLeft stops what an earlier teardown of the run could not. A hosted
// session does the same when it ends (dropKit).
func (l *Loop) tearDownLeft(run string, log *zap.Logger) {
	if err := tearDownSaved(l.Cfg.DataDir, run, log); err != nil {
		log.Warn("stop the test services", zap.Error(errors.Join(err, markFailedTeardown(l.Cfg.DataDir, run))))
	}
}

// mergeOpen: the merge that the runner began waits in one of the folders.
func (w *Workspace) mergeOpen(ctx context.Context, folders Folders) bool {
	for _, dir := range folders.Repos {
		if f, err := w.Reg.Find(dir); err == nil && f.Behind == behindConflict && mergesDefault(ctx, f.Path, f.Checkout) {
			return true
		}
	}
	return false
}

// markUnserved keeps it for the agent's prompt (behindNote).
func (w *Workspace) markUnserved(folders Folders, unserved bool) error {
	for _, dir := range folders.Repos {
		f, err := w.Reg.Find(dir)
		if err != nil {
			return err
		}
		if f.Unserved == unserved {
			continue
		}
		f.Unserved = unserved
		if err = w.Reg.Put(f); err != nil {
			return err
		}
	}
	return nil
}

// unservedNote goes with the text about the conflict.
const unservedNote = " The setup of the repo's recipe failed on this conflict, so its test services, secrets and settings are missing in this run. They come with the next one: say in your report what you could not check."

// unservedAuto: an auto run is verified by the runner, which it cannot do here.
const unservedAuto = " This run is only for the conflict: commit the merge and leave the rest of the task to the next run."

// graph is what the run goes through and what is verified in it. With only a
// conflict to solve that is the agent alone.
func (a *autoRun) graph(ctx context.Context, v *verifier) (name string, plans []*VerifyPlan, err error) {
	if a.unserved {
		return autoPipeline, nil, nil
	}
	plans, err = a.plans(ctx, v)
	return runPipeline(a.r), plans, err
}

// ended is the exit of the run: a red verify, or none where one is due, is no
// hand-over to review.
func (a *autoRun) ended(exit int, why string) (code int, reason string) {
	if a.unserved && exit == 0 && why == "" {
		why = unservedWhy
	}
	if why != "" {
		exit = 1
	}
	return exit, why
}
