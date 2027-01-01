// Package claimwaits frees urgent tasks whose claim only waits (claim_task with waits_for)
// while the session that holds it works on another task. It runs in the waiter, whether the
// project has an orchestrator or not: the claim stops every session.
package claimwaits

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Store reads the tasks of all tenants.
type Store interface {
	ParkedClaims(ctx context.Context, since, now time.Time) ([]*taskmodel.Task, error)
	UndoneWaitReleases(ctx context.Context) ([]*taskmodel.Task, error)
	WaitReleaseDone(ctx context.Context, taskID, releaseID bson.ObjectID) error
}

// Tasks releases the claim. ReleaseWait answers task.ErrTaskChanged when the task is not
// as it was seen any more.
type Tasks interface {
	ReleaseWait(ctx context.Context, seen *taskmodel.Task, sessionID string) error
	AnnounceWaitRelease(ctx context.Context, id bson.ObjectID, w *taskmodel.WaitRelease) error
	GetByID(ctx context.Context, id string) (*taskmodel.Task, error)
}

// Comments refuses an id that is there already with task.ErrCommentExists.
type Comments interface {
	CreateWithID(ctx context.Context, id bson.ObjectID, taskID, body, commentType string) (*taskmodel.Comment, error)
}

// Bindings ends what binds a session to a task. ctx has the tenant and the person.
type Bindings interface {
	// FindSession answers agentevent.ErrSessionNotFound for a session of another person.
	FindSession(ctx context.Context, sessionID string) (*eventmodel.Session, error)
	IntervalsForSession(ctx context.Context, sessionID string) ([]eventmodel.Interval, error)
	// EndBinding and EndInterval leave what a newer claim made.
	EndBinding(ctx context.Context, seen *eventmodel.Session, taskID bson.ObjectID) error
	EndInterval(ctx context.Context, seen *eventmodel.Interval, at time.Time) error
}

// Releaser releases the claims.
type Releaser struct {
	Store    Store
	Holders  orchestrator.Holders
	Tasks    Tasks
	Comments Comments
	Bindings Bindings
	Log      *zap.Logger
}

// Run releases every claim that may not wait any longer, and then finishes all releases,
// also those that an earlier run left. What fails is tried again by the next run and does
// not keep the others.
func (r *Releaser) Run(ctx context.Context) error {
	now := utc.Now()
	parked, err := r.Store.ParkedClaims(ctx, now.Add(-taskmodel.MaxParkedWait), now)
	errs := []error{err}
	for _, t := range parked {
		if err = r.release(asIamhero(ctx, t.TenantID, t.Claim.OwnerID), t); err != nil {
			errs = append(errs, fmt.Errorf("release %s: %w", t.Key, err))
		}
	}
	undone, err := r.Store.UndoneWaitReleases(ctx)
	errs = append(errs, err)
	for _, t := range undone {
		for i := range t.WaitReleases {
			w := &t.WaitReleases[i]
			if err = r.finish(asIamhero(ctx, t.TenantID, w.OwnerID), t, w); err != nil {
				errs = append(errs, fmt.Errorf("finish the release of %s: %w", t.Key, err))
			}
		}
	}
	return errors.Join(errs...)
}

func (r *Releaser) release(ctx context.Context, t *taskmodel.Task) error {
	h, err := r.Holders.Holder(ctx, t.Claim.ActorID, utc.Now())
	if err != nil || h.BusyIn == "" {
		return err
	}
	err = r.Tasks.ReleaseWait(ctx, t, h.BusyIn)
	if errors.Is(err, task.ErrTaskChanged) {
		logctx.L(ctx, r.Log).Info("a waiting claim changed before its release", zap.String("key", t.Key))
		return nil
	}
	return err
}

// finish does what follows a release. Every step can be repeated, and one that fails does
// not keep the others.
func (r *Releaser) finish(ctx context.Context, t *taskmodel.Task, w *taskmodel.WaitRelease) error {
	_, said := r.Comments.CreateWithID(ctx, w.ID, t.ID.Hex(), w.Comment(), taskmodel.CommentSystem)
	if errors.Is(said, task.ErrCommentExists) {
		said = nil
	}
	err := errors.Join(said, r.unbind(ctx, t.ID, w), r.Tasks.AnnounceWaitRelease(ctx, t.ID, w))
	if err != nil {
		return err
	}
	return r.Store.WaitReleaseDone(ctx, t.ID, w.ID)
}

// unbind: a session that worked on the task before stays bound to it, and would hide it from
// the orchestrator as long as it works.
func (r *Releaser) unbind(ctx context.Context, taskID bson.ObjectID, w *taskmodel.WaitRelease) error {
	was, err := r.Holders.Holder(ctx, w.HolderID, utc.Now())
	if err != nil {
		return err
	}
	for _, id := range was.Sessions {
		if err := r.unbindOne(ctx, id, taskID); err != nil && !errors.Is(err, agentevent.ErrSessionNotFound) {
			return err
		}
	}
	return nil
}

// unbindOne reads the claim after the binding: a session claims first and is bound then. So
// what it read is of the released claim, or the session holds the task again. A claim that
// comes later makes a new binding, which the two writes leave. Over MCP it makes only the
// interval, and the hook event of the same call binds the session.
func (r *Releaser) unbindOne(ctx context.Context, id string, taskID bson.ObjectID) error {
	s, err := r.Bindings.FindSession(ctx, id)
	if err != nil {
		return err
	}
	intervals, err := r.Bindings.IntervalsForSession(ctx, id)
	if err != nil {
		return err
	}
	t, err := r.Tasks.GetByID(ctx, taskID.Hex())
	if err != nil {
		return err
	}
	if t.Claim.ActiveAt(utc.Now()) && s.Holds(t.Claim.ActorID) {
		return nil
	}
	// The binding first: every hook event of a bound session opens an interval.
	if err = r.Bindings.EndBinding(ctx, s, taskID); err != nil {
		return err
	}
	for i := range intervals {
		if iv := &intervals[i]; iv.TaskID == taskID && iv.To == nil {
			if err = r.Bindings.EndInterval(ctx, iv, utc.Now()); err != nil {
				return err
			}
		}
	}
	return nil
}

func asIamhero(ctx context.Context, tenantID, ownerID string) context.Context {
	return actor.WithOwner(actor.Set(tenant.Set(ctx, tenantID), actor.Actor{ID: "system", Type: actor.TypeSystem, Name: "iamhero"}), ownerID)
}
