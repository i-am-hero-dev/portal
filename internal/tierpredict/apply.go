package tierpredict

import (
	"context"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
)

// stillCurrent says whether the answer is still worth storing. The task is
// read again: the owner may have set a tier while the model was thinking, and
// the run may have been replaced by a newer one. This is an early exit only;
// the write itself is guarded again (see apply).
func (p *Predictor) stillCurrent(ctx context.Context, t *taskmodel.Task, run *Run) (current bool, why string, err error) {
	fresh, err := p.Tasks.GetByID(ctx, t.ID.Hex())
	if err != nil {
		return false, "", fmt.Errorf("reload task: %w", err)
	}
	if fresh.Tier != nil && fresh.Tier.Owner != "" {
		return false, "the owner set a tier meanwhile", nil
	}
	cur, err := p.Store.Get(ctx, run.TaskID, run.Gen)
	if err != nil {
		return false, "", fmt.Errorf("reload run: %w", err)
	}
	if cur.State != StateRunning {
		return false, "a newer prediction replaced this one", nil
	}
	*t = *fresh
	return true, "", nil
}

// finish stores a validated answer on the run, then writes it to the task
// unless it came too late. Storing first (running -> applying, one
// compare-and-set that a newer run's start also contends for) means a crash
// after this point is finished from the stored answer, without asking the
// model again.
func (p *Predictor) finish(ctx context.Context, t *taskmodel.Task, run *Run, a *Answer, u usageNote) error {
	ok, why, err := p.stillCurrent(ctx, t, run)
	if err != nil {
		return err
	}
	decision := bson.D{{Key: "model", Value: u.model}, {Key: "inTokens", Value: u.inTok}, {Key: "outTokens", Value: u.outTok}, {Key: "reason", Value: a.Reason}, {Key: "input", Value: run.Input}}
	if !ok {
		tlog(ctx, p.Log).Warn("tier prediction: answer discarded", zap.String("why", why))
		_, err = p.Store.Move(ctx, run.TaskID, run.Gen, []string{StateRunning}, StateDiscarded, append(decision, bson.E{Key: "note", Value: why}))
		return err
	}
	decision = append(decision, bson.E{Key: "tier", Value: a.Tier})
	if len(a.Parts) > 0 {
		// The parts of a mixed task are kept as information only.
		decision = append(decision, bson.E{Key: "parts", Value: a.Parts})
	}
	moved, err := p.Store.Move(ctx, run.TaskID, run.Gen, []string{StateRunning}, StateApplying, decision)
	if err != nil || !moved {
		return err // not moved: a newer run superseded this one, nothing to write
	}
	run.Tier, run.Reason, run.Parts = a.Tier, a.Reason, a.Parts
	run.Model, run.InTokens, run.OutTokens = u.model, u.inTok, u.outTok
	return p.apply(ctx, t, run)
}

// apply writes the answer stored on an applying run to the task, once. The
// write is one conditional update on the task (RecordPredictedGen): it lands
// only while the owner has set no tier and no newer run has written, so a
// slow or retried run can neither overwrite nor clear a newer prediction. A
// refused write ends the run as discarded.
func (p *Predictor) apply(ctx context.Context, t *taskmodel.Task, run *Run) error {
	cost := usageNote{model: run.Model, inTok: run.InTokens, outTok: run.OutTokens}.String()
	fresh, err := p.Tasks.GetByID(ctx, t.ID.Hex())
	if err != nil {
		return fmt.Errorf("reload task: %w", err)
	}
	reason := strings.TrimSpace(run.Reason + " (" + cost + ")")
	wrote, err := p.Tiers.RecordPredictedGen(ctx, fresh, run.Gen, run.Tier, reason)
	if err != nil {
		return fmt.Errorf("record predicted tier: %w", err)
	}
	if !wrote {
		why := refusedWhy(fresh, run.Gen)
		tlog(ctx, p.Log).Warn("tier prediction: write refused", zap.String("why", why))
		_, err = p.Store.Move(ctx, run.TaskID, run.Gen, []string{StateApplying}, StateDiscarded, bson.D{{Key: "note", Value: "the owner decided or a newer prediction wrote first"}})
		return err
	}
	tlog(ctx, p.Log).Info("tier prediction: written", zap.String("tier", run.Tier), sinceCreate(ctx))
	_, err = p.Store.Move(ctx, run.TaskID, run.Gen, []string{StateApplying}, StateApplied, nil)
	return err
}

// refusedWhy says, for the log, which of the guards refused a write: the
// owner's tier, or a newer run that started or wrote. It reads the task as it
// was just before the write, so it is a best reading, not a second guard.
func refusedWhy(t *taskmodel.Task, gen string) string {
	switch {
	case t.Tier != nil && t.Tier.Owner != "":
		return "owner tier is set"
	case t.Tier != nil && t.Tier.PredictedGen > gen:
		return "a newer run wrote (" + t.Tier.PredictedGen + ")"
	case t.Tier != nil && t.Tier.StartedGen != "" && t.Tier.StartedGen != gen:
		return "a newer run started (" + t.Tier.StartedGen + ")"
	}
	return "the guarded write matched nothing"
}
