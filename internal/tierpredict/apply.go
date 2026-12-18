package tierpredict

import (
	"context"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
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
	decision := bson.D{{Key: "model", Value: u.model}, {Key: "inTokens", Value: u.inTok}, {Key: "outTokens", Value: u.outTok}, {Key: "reason", Value: a.Reason}}
	if !ok {
		p.Log.Info("tier prediction discarded", zap.String("task", t.Key), zap.String("why", why))
		_, err = p.Store.Move(ctx, run.TaskID, run.Gen, []string{StateRunning}, StateDiscarded, append(decision, bson.E{Key: "note", Value: why}))
		return err
	}
	if a.Tier != "" {
		decision = append(decision, bson.E{Key: "tier", Value: a.Tier})
	} else {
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
	wrote := true
	switch {
	case run.Tier != "":
		reason := strings.TrimSpace(run.Reason + " (" + cost + ")")
		wrote, err = p.Tiers.RecordPredictedGen(ctx, fresh, run.Gen, run.Tier, reason)
	default:
		// A split: the task has no predicted tier while the proposal waits, so
		// an older prediction cannot unlock auto-merge. The entry is written
		// even when there was no earlier prediction: the history then says the
		// model was asked, what it cost, and why there is no tier.
		wrote, err = p.Tiers.RecordPredictedGen(ctx, fresh, run.Gen, "", "a split is proposed; the earlier prediction no longer stands ("+cost+")")
	}
	if err != nil {
		return fmt.Errorf("record predicted tier: %w", err)
	}
	if !wrote {
		p.Log.Info("tier prediction discarded", zap.String("task", run.TaskID), zap.String("why", "the owner decided or a newer prediction wrote first"))
		_, err = p.Store.Move(ctx, run.TaskID, run.Gen, []string{StateApplying}, StateDiscarded, bson.D{{Key: "note", Value: "the owner decided or a newer prediction wrote first"}})
		return err
	}
	if run.Tier != "" {
		_, err = p.Store.Move(ctx, run.TaskID, run.Gen, []string{StateApplying}, StateApplied, nil)
		return err
	}
	moved, err := p.Store.Move(ctx, run.TaskID, run.Gen, []string{StateApplying}, StateProposed, nil)
	if err != nil || !moved {
		return err
	}
	return p.ask(ctx, fresh, run)
}

// ask puts the proposal to the owner as a question, once: the question id is
// stored on the run, and a run that has one is not asked again.
func (p *Predictor) ask(ctx context.Context, t *taskmodel.Task, run *Run) error {
	fresh, err := p.Store.Get(ctx, run.TaskID, run.Gen)
	if err != nil {
		return fmt.Errorf("reload run: %w", err)
	}
	if fresh.State != StateProposed || fresh.QuestionID != "" {
		return nil
	}
	// A crash between asking and storing the id must not ask twice.
	cur, err := p.Tasks.GetByID(ctx, t.ID.Hex())
	if err != nil {
		return fmt.Errorf("reload task: %w", err)
	}
	// Work began since the proposal was made: do not ask for a split nobody
	// can use.
	if why := workStartedWhy(cur); why != "" {
		_, err = p.Store.Move(ctx, run.TaskID, run.Gen, []string{StateProposed}, StateDropped, bson.D{{Key: "note", Value: "no split offered: " + why}})
		return err
	}
	for i := range cur.Questions {
		if cur.Questions[i].Ref == RefPrefix+run.Gen {
			return p.Store.SetQuestion(ctx, run.TaskID, run.Gen, cur.Questions[i].ID)
		}
	}
	_, qs, err := p.Tasks.AskQuestions(ctx, t.ID.Hex(), []task.QuestionInput{questionFor(fresh)})
	if err != nil {
		return fmt.Errorf("ask the owner about the split: %w", err)
	}
	return p.Store.SetQuestion(ctx, run.TaskID, run.Gen, qs[0].ID)
}
