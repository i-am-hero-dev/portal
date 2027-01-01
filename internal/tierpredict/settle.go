package tierpredict

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// Settler settles the split proposals that were waiting for the owner when
// the owner stopped being asked: each takes the strictest tier of its parts,
// as a new mixed task does, and its question leaves the owner's list. It is
// safe to run any number of times: every step is repeatable and a run that is
// settled is no longer listed.
type Settler struct {
	Tiers Tiers
	Tasks Tasks
	Store Store
	Log   *zap.Logger
}

// Run settles every proposed run of every tenant, and redoes the runs an
// earlier version of this pass marked applied without writing the tier. A run that fails is logged
// and left for the next pass; the error makes Temporal retry the activity.
func (s *Settler) Run(ctx context.Context) error {
	logctx.L(ctx, s.Log).Info("split proposal settling started")
	runs, err := s.Store.ListProposed(ctx)
	if err != nil {
		return fmt.Errorf("list proposals: %w", err)
	}
	// Runs an earlier settling marked applied without writing the tier (see
	// settle) are done again, once: they carry a note afterwards.
	unwritten, err := s.Store.ListSettledUnwritten(ctx)
	if err != nil {
		return fmt.Errorf("list settled runs: %w", err)
	}
	runs = append(runs, unwritten...)
	failed := 0
	for _, r := range runs {
		if err = s.settle(ctx, r); err != nil {
			failed++
			logctx.L(ctx, s.Log).Warn("could not settle a split proposal", zap.String("task", r.TaskID), zap.String("gen", r.Gen), zap.Error(err))
		}
	}
	logctx.L(ctx, s.Log).Info("split proposals settled", zap.Int("found", len(runs)), zap.Int("failed", failed))
	if failed > 0 {
		return fmt.Errorf("%d of %d split proposals could not be settled", failed, len(runs))
	}
	return nil
}

// stuck reports whether an applied run left its task without a tier: the task
// still carries the run's own generation (the proposal wrote it when it
// cleared the tier) and no predicted tier. A task whose tier is set, or that a
// newer run or the owner has moved on, is not stuck.
func stuck(t *taskmodel.Task, r *Run) bool {
	return t.Tier != nil && t.Tier.PredictedGen == r.Gen && t.Tier.Predicted == "" && !taskmodel.IsClosed(t.Status)
}

// noteApplied is for a run that is already applied and has no note: when its
// task is not stuck, it is only noted as checked, so the next pass does not
// look at it again; a stuck one goes on through settle like a proposal.
func (s *Settler) noteApplied(ctx context.Context, r *Run) error {
	tlog(ctx, s.Log).Info("tier settle: applied run checked, nothing to redo")
	_, err := s.Store.Move(ctx, r.TaskID, r.Gen, []string{StateApplied}, StateApplied, bson.D{{Key: "note", Value: noteChecked}})
	return err
}

// noteChecked marks an applied run a settling pass looked at and left alone.
const noteChecked = "checked by the settling pass"

// settle takes the order record tier, close question, move run: a crash
// between two steps is finished by the next pass, because the run is still
// listed until its last step and each step can be repeated.
func (s *Settler) settle(ctx context.Context, r *Run) error {
	ctx = actor.Set(tenant.Set(ctx, r.TenantID), actor.Actor{ID: "tier-predict", Type: actor.TypeSystem, Name: "tier-predict"})
	t, err := s.Tasks.GetByID(ctx, r.TaskID)
	if err != nil {
		return fmt.Errorf("load task: %w", err)
	}
	ctx = withTrace(ctx, t, r.Gen, TriggerSettle)
	lg := tlog(ctx, s.Log)
	if r.State == StateApplied && !stuck(t, r) {
		return s.noteApplied(ctx, r)
	}
	lg.Info("tier settle: started", zap.String("run_state", r.State), zap.Int("parts", len(r.Parts)), zap.String("part_tiers", partNames(r.Parts)))
	if taskmodel.IsClosed(t.Status) {
		return s.finish(ctx, t, r, StateDropped, "the task was closed before the proposal was settled", "the task was closed")
	}
	active, err := s.Tiers.Active(ctx, t.ProjectID)
	if err != nil {
		return fmt.Errorf("read tier set: %w", err)
	}
	if active.Reading {
		return tasktier.ErrFileNotRead
	}
	a := resolveMixed(&Answer{Parts: r.Parts, Reason: r.Reason}, active.Set)
	lg.Info("tier settle: resolved", zap.String("tier", a.Tier), zap.String("resolution", a.Resolution))
	// The write is made under a generation of its own, taken over from the
	// proposal's run only while no newer prediction exists. The proposal's run
	// already wrote its generation on the task when it cleared the tier, and
	// the guarded write treats a repeat of a generation as "already written":
	// under the run's own generation it would report success and store
	// nothing. The new generation is the run's with a suffix, so it sorts after
	// the run and before any run that starts later (those differ earlier in
	// the id), and a repeat after a crash takes over and writes under the same
	// one: the write is then a replay, not a second history entry.
	gen := r.Gen + settleGenSuffix
	marked, err := s.Tiers.TakeOverPrediction(ctx, t, r.Gen, gen)
	if err != nil {
		return fmt.Errorf("mark settling started: %w", err)
	}
	if !marked {
		lg.Warn("tier settle: a newer prediction started, nothing written", zap.String("settle_gen", gen))
		return s.finish(ctx, t, r, StateDropped, "a newer prediction started", "the proposal was not applied: a newer prediction started")
	}
	wrote, err := s.Tiers.RecordPredictedGen(ctx, t, gen, a.Tier, a.Reason+" (settled by the system)")
	if err != nil {
		return fmt.Errorf("record predicted tier: %w", err)
	}
	if !wrote {
		lg.Warn("tier settle: write refused", zap.String("settle_gen", gen), zap.String("why", refusedWhy(t, gen)))
	}
	if wrote {
		lg.Info("tier settle: written", zap.String("tier", a.Tier), zap.String("settle_gen", gen))
	}
	if !wrote {
		// The owner set a tier, or a newer run wrote: this proposal decides nothing.
		return s.finish(ctx, t, r, StateDropped, "the owner decided or a newer prediction wrote first", "the proposal was not applied: the owner decided or a newer prediction wrote first")
	}
	why := "the system applied the strictest tier (" + a.Tier + ") of the parts"
	if a.Tier == "" {
		why = "the system found no single tier that holds back all the parts, so none is predicted"
	}
	return s.finish(ctx, t, r, StateApplied, "settled by the system", why)
}

// settleGenSuffix makes the generation a settling writes under from its run's.
const settleGenSuffix = "z"

// finish closes the task's split questions, then moves the run.
func (s *Settler) finish(ctx context.Context, t *taskmodel.Task, r *Run, state, note, why string) error {
	if err := s.Tasks.CloseSplitOffers(ctx, t.ID.Hex(), why); err != nil {
		return fmt.Errorf("close the split question: %w", err)
	}
	set := bson.D{}
	if note != "" {
		set = append(set, bson.E{Key: "note", Value: note})
	}
	if _, err := s.Store.Move(ctx, r.TaskID, r.Gen, []string{r.State}, state, set); err != nil {
		return fmt.Errorf("move the run: %w", err)
	}
	tlog(ctx, s.Log).Info("tier settle: finished", zap.String("final_state", state), zap.String("note", note), sinceCreate(ctx))
	return nil
}
