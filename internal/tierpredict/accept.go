package tierpredict

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/temporal"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// Accepter creates the subtasks of an accepted split. It is safe to run
// again at any point: the run records each subtask as it is made, a part that
// has one is skipped, and a finished run does nothing.
type Accepter struct {
	Tiers Tiers
	Tasks Tasks
	Store Store
	Log   *zap.Logger
	// Notes leaves a note on the task when its split is skipped; optional.
	Notes Noter
}

// skipKey makes the subtasks' creation skip the tier prediction: they carry
// the tier the proposal gave them, which is not to be second-guessed.
type skipKey struct{}

// WithoutPrediction marks ctx so that creating a task under it does not start
// a prediction.
func WithoutPrediction(ctx context.Context) context.Context {
	return context.WithValue(ctx, skipKey{}, true)
}

func predictionSkipped(ctx context.Context) bool {
	v, _ := ctx.Value(skipKey{}).(bool)
	return v
}

// Run creates the subtasks of run in.Gen, once.
func (a *Accepter) Run(ctx context.Context, in Input) error {
	if _, err := bson.ObjectIDFromHex(in.TaskID); err != nil || in.TenantID == "" || in.Gen == "" {
		return temporal.NewNonRetryableApplicationError("bad tier split input", "BadInput", err)
	}
	ctx = WithoutPrediction(actor.Set(tenant.Set(ctx, in.TenantID), actor.Actor{ID: "tier-predict", Type: actor.TypeSystem, Name: "tier-predict"}))
	// Only a proposed run starts; an accepting one is a retry; anything else
	// (accepted, refused, superseded) was settled already.
	if _, err := a.Store.Move(ctx, in.TaskID, in.Gen, []string{StateProposed}, StateAccepting, nil); err != nil {
		return err
	}
	run, err := a.Store.Get(ctx, in.TaskID, in.Gen)
	if err != nil {
		return fmt.Errorf("load run: %w", err)
	}
	if run.State != StateAccepting {
		a.Log.Info("tier split not accepted: the proposal is settled", zap.String("task", in.TaskID), zap.String("state", run.State))
		return nil
	}
	parent, err := a.Tasks.GetByID(ctx, in.TaskID)
	if err != nil {
		return fmt.Errorf("load task: %w", err)
	}
	ordered, err := Order(run.Parts)
	if err != nil {
		return temporal.NewNonRetryableApplicationError(err.Error(), "BadSplit", err)
	}
	// The proposal was checked against the set of that moment; the set may
	// have changed since. Before the first subtask exists the whole proposal
	// is checked again, and a stale one ends visibly instead of leaving a
	// split half made.
	if len(run.Children) == 0 {
		// The answer may come long after the proposal: if the work began in
		// between, subtasks would duplicate it. Nothing is created.
		if why := workStartedWhy(parent); why != "" {
			return a.skip(ctx, parent, in, why)
		}
		if why, serr := a.staleWhy(ctx, parent, run); serr != nil || why != "" {
			if serr != nil {
				return serr
			}
			a.Log.Warn("tier split not accepted", zap.String("task", in.TaskID), zap.String("why", why))
			_, err = a.Store.Move(ctx, in.TaskID, in.Gen, []string{StateAccepting}, StateDropped, bson.D{{Key: "note", Value: why}})
			return err
		}
	}
	children, err := a.createAll(ctx, parent, run, ordered)
	if err != nil {
		return err
	}
	if err = a.link(ctx, ordered, children); err != nil {
		return err
	}
	_, err = a.Store.Move(ctx, in.TaskID, in.Gen, []string{StateAccepting}, StateAccepted, nil)
	return err
}

// skip ends an accepting run without creating anything and says why on the
// task. A failed note is logged; the run's own note already holds the reason.
func (a *Accepter) skip(ctx context.Context, parent *taskmodel.Task, in Input, why string) error {
	a.Log.Warn("tier split not accepted", zap.String("task", in.TaskID), zap.String("why", why))
	if _, err := a.Store.Move(ctx, in.TaskID, in.Gen, []string{StateAccepting}, StateDropped, bson.D{{Key: "note", Value: "the split was skipped: " + why}}); err != nil {
		return err
	}
	if a.Notes != nil {
		if err := a.Notes.Note(ctx, parent.ID.Hex(), skippedNote(why)); err != nil {
			a.Log.Warn("could not leave the split note", zap.String("task", in.TaskID), zap.Error(err))
		}
	}
	return nil
}

// createAll creates the missing subtasks in dependency order and returns the
// hex id of each part's subtask. Each part's id is reserved on the run before
// the task is created and the task is created under that id, so a crash at
// any point, or two activities running at once, end with one task per part:
// the second attempt finds the task by its id, or collides with it.
func (a *Accepter) createAll(ctx context.Context, parent *taskmodel.Task, run *Run, ordered []Part) (map[string]string, error) {
	children := map[string]string{}
	for _, p := range ordered {
		id, err := a.Store.ReserveChild(ctx, run.TaskID, run.Gen, p.ID, bson.NewObjectID().Hex())
		if err != nil {
			return nil, err
		}
		children[p.ID] = id
		if _, err = a.Tasks.GetByID(ctx, id); err == nil {
			continue // made by an earlier attempt
		} else if !errors.Is(err, task.ErrTaskNotFound) {
			return nil, fmt.Errorf("look for subtask %s: %w", p.ID, err)
		}
		_, err = a.Tasks.Create(ctx, &task.CreateInput{
			ID: id, ProjectID: parent.ProjectID.Hex(), ParentTaskID: parent.ID.Hex(), Title: p.Title,
			Description: describe(parent, p), Type: parent.Type, Priority: parent.Priority,
		})
		if err != nil {
			// A concurrent attempt may have made it between the look and the
			// create: the id is taken, which is the outcome we want.
			if _, gerr := a.Tasks.GetByID(ctx, id); gerr != nil {
				return nil, fmt.Errorf("create subtask %s: %w", p.ID, err)
			}
		}
	}
	return children, nil
}

// link gives each subtask its predicted tier and the tasks it waits for.
func (a *Accepter) link(ctx context.Context, ordered []Part, children map[string]string) error {
	for _, p := range ordered {
		child, err := a.Tasks.GetByID(ctx, children[p.ID])
		if err != nil {
			return fmt.Errorf("load subtask %s: %w", p.ID, err)
		}
		if len(p.After) > 0 && len(child.DependsOn) == 0 {
			deps := make([]string, 0, len(p.After))
			for _, id := range p.After {
				deps = append(deps, children[id])
			}
			if _, err = a.Tasks.Update(ctx, child.ID.Hex(), &task.UpdateInput{DependsOn: deps}); err != nil {
				return fmt.Errorf("set dependencies of subtask %s: %w", p.ID, err)
			}
		}
		if child.Tier != nil && child.Tier.Predicted == p.Tier {
			continue
		}
		if err = a.Tiers.RecordPredicted(ctx, child, p.Tier, "from the split the owner accepted"); err != nil {
			return fmt.Errorf("record tier of subtask %s: %w", p.ID, err)
		}
	}
	return nil
}

// describe is a subtask's description: what it covers and where it came from.
func describe(parent *taskmodel.Task, p Part) string {
	var b strings.Builder
	if p.Covers != "" {
		b.WriteString(p.Covers + "\n\n")
	}
	b.WriteString("Split from " + parent.Key + ": " + parent.Title)
	return b.String()
}

// staleWhy says why the proposal can no longer be carried out against the set
// in force now, or "" when it still can.
func (a *Accepter) staleWhy(ctx context.Context, parent *taskmodel.Task, run *Run) (string, error) {
	active, err := a.Tiers.Active(ctx, parent.ProjectID)
	if err != nil {
		return "", fmt.Errorf("read tier set: %w", err)
	}
	if _, err = checkParts(run.Parts, active.Set); err != nil {
		// A stale proposal is an outcome the caller records, not a failure.
		return "the tier set changed since the proposal, so nothing was created: " + err.Error(), nil //nolint:nilerr
	}
	return "", nil
}
