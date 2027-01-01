package reaction

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// What the end of a review touches.
type (
	// Tasks is the task as the effects use it.
	Tasks interface {
		Get(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
		Comment(ctx context.Context, id bson.ObjectID, body string) error
		Review(ctx context.Context, id bson.ObjectID, rv *taskmodel.Review) error
		// SendBack moves the task to in progress because of a back on the commit sha.
		// It moves nothing, and says so, when somebody moved the task since it was
		// read as seen.
		SendBack(ctx context.Context, seen *taskmodel.Task, sha string) (moved bool, err error)
		// RestoreReview undoes the move of a back that an ok on its commit replaced.
		RestoreReview(ctx context.Context, id bson.ObjectID) error
	}
	// Said reserves a one-time key, so a repeated step says nothing twice.
	Said interface {
		Reserve(ctx context.Context, taskID bson.ObjectID, key string) (bool, error)
		Release(ctx context.Context, taskID bson.ObjectID, key string) error
	}
	// Merger judges a PR that waited once more.
	Merger interface {
		Again(ctx context.Context, req delivery.AutoMergeRequest) error
	}
)

// Effects tells the task how a review ended.
type Effects struct {
	Records    Records
	Tasks      Tasks
	Said       Said
	Deliveries delivery.Storage
	Merge      Merger // nil = this hub merges nothing
	Owner      Owner
	Seats      *Seats
	OKStands   OKStands // nil: every back counts
	// File files the follow-ups of a set-aside verdict whose record says to (FileFollowUps);
	// safe to repeat. nil: they are not filed.
	File OKStands
}

// Owner tells a person that something waits for them.
type Owner interface {
	// ReviewMissing: nobody reviewed the task's change. waits: merging or closing
	// it is held until the person decides.
	ReviewMissing(ctx context.Context, userID, taskKey, why string, waits bool) error
}

// Finish says the verdict (or that there is none) on the task and acts on it.
// It is safe to repeat: each part is done once.
func (e *Effects) Finish(ctx context.Context, id bson.ObjectID) (err error) {
	r, err := e.Records.Get(ctx, id)
	if err != nil {
		return err
	}
	defer func() { // the last thing: from here on a new review can take its place
		if err == nil && r.setAside() {
			err = e.Records.Finished(ctx, id)
		}
	}()
	if r.State != StateRequested || r.Stale {
		// After the comment with the verdict, or the commit would seem to have none.
		defer func() {
			if err == nil {
				err = e.Seats.Leave(ctx, r, r.Last())
			}
		}()
	}
	switch r.State {
	case StateFailed, StateExpired:
		if err = e.once(ctx, r, "nobody", func() error { return e.Tasks.Comment(ctx, r.TaskID, nobodyText(r)) }); err != nil {
			return err
		}
		if err = e.mergeAgain(ctx, r); err != nil {
			return err
		}
		// A codex review is the person's own session not answering: they hear of
		// it also when nothing waits.
		held := r.HoldsMerge() || r.HoldsClose()
		if !held && r.Review != tasktier.ReviewCodex {
			return nil
		}
		return e.once(ctx, r, "owner", func() error { return e.Owner.ReviewMissing(ctx, r.person(), r.TaskKey, r.Reason, held) })
	case StateOK, StateBack:
		if r.Verdict == nil {
			return fmt.Errorf("review %s is %s without a verdict", id.Hex(), r.State)
		}
		// A session posted its own review comment, under its own name, and so did the
		// reviewer of a review that somebody else started.
		if a := r.Last(); (a == nil || a.Session == "") && !r.Taken {
			if err = e.once(ctx, r, "verdict", func() error { return e.post(ctx, r) }); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	if r.setAside() {
		return nil
	}
	// Advisory, or a newer commit is under review: the task stays where it is.
	if r.State == StateBack && r.Holds != tasktier.HoldsNone && !r.Stale && !r.Taken {
		if err = e.once(ctx, r, "moved", func() error { return e.sendBack(ctx, r) }); err != nil {
			return err
		}
	}
	// Safe to repeat: it looks at how the task came to work each time.
	if r.State == StateOK && !r.Stale {
		if err = e.Tasks.RestoreReview(ctx, r.TaskID); err != nil {
			return fmt.Errorf("put %s back in review: %w", r.TaskKey, err)
		}
	}
	return e.mergeAgain(ctx, r)
}

// sendBack returns a task in review to its author.
func (e *Effects) sendBack(ctx context.Context, r *Record) error {
	t, err := e.Tasks.Get(ctx, r.TaskID)
	if err != nil {
		return fmt.Errorf("load task: %w", err)
	}
	if t.WorkStatus() != taskmodel.StatusReview {
		return nil // a person or the author moved it already
	}
	// Read after the task: a newer commit handed over before that shows here, one
	// handed over later is a newer round of the task.
	now, err := e.Records.Get(ctx, r.ID)
	if err != nil {
		return err
	}
	if now.Stale || !now.isOfRound(t) {
		return nil
	}
	if _, err = e.Tasks.SendBack(ctx, t, r.SHA); err != nil {
		return fmt.Errorf("move %s back: %w", t.Key, err)
	}
	return nil
}

// mergeAgain wakes auto-merge for the open PRs whose head is the commit: it
// merges them after an ok, and else says on the task why it does not.
func (e *Effects) mergeAgain(ctx context.Context, r *Record) error {
	if e.Merge == nil {
		return nil
	}
	rec, err := e.Deliveries.Find(ctx, r.TaskID)
	if errors.Is(err, delivery.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load the delivery record: %w", err)
	}
	for i := range rec.PRs {
		pr := &rec.PRs[i]
		if pr.State != deliverymodel.PROpen || pr.HeadSHA != r.SHA || !strings.EqualFold(pr.Repo, r.Repo) {
			continue
		}
		req := delivery.AutoMergeRequest{TenantID: r.TenantID, ProjectID: r.ProjectID, TaskID: r.TaskID, Repo: pr.Repo, PR: pr.Number, SHA: pr.HeadSHA}
		if err = e.Merge.Again(ctx, req); err != nil {
			return fmt.Errorf("judge PR #%d again: %w", pr.Number, err)
		}
	}
	return nil
}

// NotPlanned says once per reason that a hand-over got no review at all. again: its tests are
// not known either, and it is tried again.
func (e *Effects) NotPlanned(ctx context.Context, taskID bson.ObjectID, why string, again bool) error {
	return e.underKey(ctx, taskID, "reaction-plan-"+why, "plan", func() error {
		text := "Not everything in this hand-over could get a review: " + why + ". Hand the task over again when that is put right."
		if again {
			text += " Until its tests are known no review of it can start. iamhero tries again every 10 minutes."
		}
		return e.Tasks.Comment(ctx, taskID, text)
	})
}

// NoReview says once per hand-over why what of it gets no review although nothing failed.
func (e *Effects) NoReview(ctx context.Context, taskID bson.ObjectID, handOver, what, why string) error {
	return e.underKey(ctx, taskID, "reaction-plan-none-"+handOver, "plan", func() error {
		return e.Tasks.Comment(ctx, taskID, "This hand-over started no review of "+what+" by itself: "+why+". If it needs one, start it (`start_review`), or hand the task over again when that has changed.")
	})
}

// PlanWaits says once per hand-over why its reviews are late. NotPlanned follows when the
// plan is given up.
func (e *Effects) PlanWaits(ctx context.Context, taskID bson.ObjectID, handOver, why string) error {
	return e.underKey(ctx, taskID, "reaction-plan-waits-"+handOver, "plan", func() error {
		return e.Tasks.Comment(ctx, taskID, "Not every review of this hand-over could be planned yet: "+why+". iamhero keeps trying for a few more minutes; nobody has to do anything now.")
	})
}

// PushNotReviewed is NotPlanned for work that nobody handed over, once per look.
func (e *Effects) PushNotReviewed(ctx context.Context, taskID bson.ObjectID, look, why string) error {
	return e.underKey(ctx, taskID, "reaction-pushed-"+look, "pushed", func() error {
		return e.Tasks.Comment(ctx, taskID, "What was pushed after the last review got no review by itself: "+why+". Hand the task over to get one.")
	})
}

// once runs do under a key of its own.
func (e *Effects) once(ctx context.Context, r *Record, what string, do func() error) error {
	return e.underKey(ctx, r.TaskID, "reaction-"+r.ID.Hex()+"-"+what, what, do)
}

// underKey runs do unless its key was used; a failure gives the key back.
func (e *Effects) underKey(ctx context.Context, taskID bson.ObjectID, key, what string, do func() error) error {
	mine, err := e.Said.Reserve(ctx, taskID, key)
	if err != nil {
		return fmt.Errorf("reserve %s: %w", what, err)
	}
	if !mine {
		return nil
	}
	if err = do(); err != nil {
		if rerr := e.Said.Release(context.WithoutCancel(ctx), taskID, key); rerr != nil {
			return errors.Join(err, rerr)
		}
		return err
	}
	return nil
}
