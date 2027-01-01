// Package tasks makes one task of each stored finding of the security scan, so that
// somebody takes it. The sweep of the scan calls it every 10 minutes.
package tasks

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Batch is how many findings one sweep files at most.
const Batch = 20

// creatorID is the system actor that creates the tasks.
const creatorID = "security-scan"

// Tier is the tier the scan predicts for the task of a finding.
const Tier = "security"

// Store is the part of the findings store that the filing needs.
type Store interface {
	Waiting(ctx context.Context, limit int) ([]model.Finding, error)
	Linked(ctx context.Context, id bson.ObjectID, key string) error
	Tried(ctx context.Context, id bson.ObjectID, at time.Time) error
}

// Finder finds the task that a finding already has, a deleted one too.
type Finder interface {
	FindBySecFinding(ctx context.Context, projectID, findingID bson.ObjectID) (*taskmodel.Task, error)
}

// Tasks creates the task and finds the one a finding already has.
type Tasks interface {
	Finder
	Create(ctx context.Context, in *task.CreateInput) (*taskmodel.Task, error)
}

// Tiers writes the scan's seed of a task's tier, as one conditional write.
type Tiers interface {
	CanPredict(ctx context.Context, t *taskmodel.Task, name string) (bool, error)
	RecordSeed(ctx context.Context, t *taskmodel.Task, name string) (bool, error)
}

// Filer makes the tasks.
type Filer struct {
	Store Store
	Tasks Tasks
	Tiers Tiers
	Log   *zap.Logger
}

// FileWaiting makes the tasks of up to Batch findings that wait. One that fails is
// marked tried and goes behind the others that failed; it never stops them.
func (f *Filer) FileWaiting(ctx context.Context) (filed, failed int, err error) {
	waiting, err := f.Store.Waiting(ctx, Batch)
	if err != nil {
		return 0, 0, err
	}
	for i := range waiting {
		if err = ctx.Err(); err != nil {
			return filed, failed, fmt.Errorf("file the findings that wait: %w", err) // the rest was not tried
		}
		fd := &waiting[i]
		tctx := tenant.Set(ctx, fd.TenantID)
		if ferr := f.file(tctx, fd); ferr != nil {
			failed++
			// The finding's id only: the error may name its path, which is masked, but never its line.
			logctx.L(ctx, f.Log).Warn("security finding: its task was not made", zap.String("finding", fd.ID.Hex()), zap.Error(ferr))
			if terr := f.tried(tctx, fd.ID); terr != nil {
				logctx.L(ctx, f.Log).Warn("security finding: mark tried", zap.String("finding", fd.ID.Hex()), zap.Error(terr))
			}
			continue
		}
		filed++
	}
	return filed, failed, nil
}

// tried marks the failure also when the time of the sweep ended in it: a finding that
// takes too long would else keep the place of the others that failed.
func (f *Filer) tried(ctx context.Context, id bson.ObjectID) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return f.Store.Tried(ctx, id, utc.Now())
}

// file makes the finding's task, or finds the one it has, seeds its tier and links it.
func (f *Filer) file(ctx context.Context, fd *model.Finding) error {
	ctx = actor.Set(ctx, actor.Actor{ID: creatorID, Type: actor.TypeSystem, Name: "iamhero"})
	t, err := f.taskOf(ctx, fd)
	if errors.Is(err, project.ErrProjectNotFound) {
		return f.Store.Linked(ctx, fd.ID, "") // the project is gone: no task will ever come, stop waiting
	}
	if err != nil {
		return err
	}
	if err = f.seed(ctx, fd, t); err != nil {
		return err // the finding keeps waiting: the retry finds the task and seeds once
	}
	return f.Store.Linked(ctx, fd.ID, t.Key)
}

// taskOf finds the task of the finding, a deleted one included, or makes it. A refused
// create counts only when the finding's task is found after it: two sweeps at once, or a
// first try whose answer was lost.
func (f *Filer) taskOf(ctx context.Context, fd *model.Finding) (*taskmodel.Task, error) {
	t, err := f.Tasks.FindBySecFinding(ctx, fd.ProjectID, fd.ID)
	if err == nil || !errors.Is(err, task.ErrTaskNotFound) {
		return t, err
	}
	id := fd.ID
	t, err = f.Tasks.Create(ctx, &task.CreateInput{
		ProjectID: fd.ProjectID.Hex(), Title: Title(fd), Description: Text(fd), Type: taskmodel.TypeBug,
		Priority: Priority(fd), SecFinding: &id,
	})
	if err == nil {
		return t, nil
	}
	found, ferr := f.Tasks.FindBySecFinding(ctx, fd.ProjectID, fd.ID)
	if ferr == nil {
		return found, nil
	}
	return nil, fmt.Errorf("make the task of a security finding: %w", err)
}

// seed gives the task the tier security, once. It returns nil when the finding may be
// linked; after an error the finding waits and a later sweep looks again. A task that is
// not eligible gets no seed, and the usual prediction of its creation stands.
func (f *Filer) seed(ctx context.Context, fd *model.Finding, t *taskmodel.Task) error {
	if seedDecided(t) {
		return nil
	}
	can, err := f.Tiers.CanPredict(ctx, t, Tier)
	if err != nil || !can {
		return err
	}
	ok, err := f.Tiers.RecordSeed(ctx, t, Tier)
	if err != nil {
		return fmt.Errorf("seed the tier of %s: %w", t.Key, err)
	}
	if ok {
		return nil
	}
	// Refused: somebody wrote between the read and the write. Only what is stored decides.
	fresh, err := f.Tasks.FindBySecFinding(ctx, fd.ProjectID, fd.ID)
	if err != nil {
		return fmt.Errorf("read %s again: %w", t.Key, err)
	}
	if !seedDecided(fresh) {
		return fmt.Errorf("seed the tier of %s: the task changed meanwhile, a later sweep looks again", t.Key)
	}
	return nil
}

// seedDecided says that no seed is to be written: the task is deleted, the owner or the
// reader of its text decided, or the seed is there.
func seedDecided(t *taskmodel.Task) bool {
	if t.DeletedAt != nil {
		return true
	}
	if t.Tier == nil {
		return false
	}
	return t.Tier.Owner != "" || t.Tier.PredictedByReader ||
		slices.ContainsFunc(t.Tier.History, func(ch tasktier.Change) bool { return ch.Reason == tasktier.SeedReason })
}
