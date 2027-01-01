package wire

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/followup"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// FilePending files the follow-ups of every stored review that still has some to file: of a
// check, and of an asked review whose verdict was taken. It is safe to repeat, also from an
// old list: a finding of a review that a task has is not filed again, whatever became of that
// task. One that fails is tried by the next sweep and holds up no other; a deleted task has
// none to file.
func (c *Checks) FilePending(ctx context.Context) error {
	waiting, err := c.Marks.Unfiled(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, said := range waiting {
		tctx := actor.Set(tenant.Set(ctx, said.TenantID), actor.Actor{ID: "reviewer", Type: actor.TypeSystem, Name: "reviewer"})
		if err = c.filePending(tctx, said); err != nil && !errors.Is(err, task.ErrTaskNotFound) {
			errs = append(errs, fmt.Errorf("follow-ups of review %s: %w", said.ID.Hex(), err))
		}
	}
	return errors.Join(errs...)
}

func (c *Checks) filePending(ctx context.Context, said *taskmodel.Comment) error {
	stored := *said.Review
	sha := ""
	if of := stored.UnfiledOf; of != nil {
		r, err := c.Records.Get(ctx, of.Record)
		if errors.Is(err, reaction.ErrNotFound) {
			return c.record(ctx, said.ID, "", "")
		}
		if err != nil {
			return err
		}
		file, wait, err := c.mayFile(ctx, r, of, said.ID)
		if err != nil || wait {
			return err
		}
		if !file {
			return c.record(ctx, said.ID, "", "")
		}
		sha = r.SHA
	}
	pending := taskmodel.Review{FollowUps: stored.Unfiled}
	work := pending.ToFile(0)
	if len(work) == 0 {
		return c.record(ctx, said.ID, "", "")
	}
	key, err := c.file(followup.Protect(ctx, &stored), said.TaskID.Hex(), said.ID, sha, work)
	if err != nil {
		return err
	}
	stored.ApplyFiled(work)
	stored.MarkFiled(key)
	return c.record(taskmodel.WithFiledWork(ctx, work), said.ID, key, stored.CommentMarkdown())
}

// mayFile says whether the stored answer in comment files its follow-ups. wait: not known
// yet. Neither of both: it files nothing.
func (c *Checks) mayFile(ctx context.Context, r *reaction.Record, of *taskmodel.ReviewRun, comment bson.ObjectID) (file, wait bool, err error) {
	// The verdict that settled the record files by itself, and one that was taken stays taken.
	if r.SettledBy(of.Run) || r.TookLate(of.Run, comment) {
		return true, false, nil
	}
	over, drop := r.FollowUpsNow(of.Run)
	if !of.RecordTakes {
		return c.mayFileOld(ctx, r, of, comment, over, drop)
	}
	if !of.Late && !over && !drop {
		return false, true, nil
	}
	// Any other one files once the record takes it, as the hub does.
	file, err = c.Records.AnswerLate(ctx, of.Record, of.Run, comment)
	return file, false, err
}

// mayFileOld is mayFile for an answer stored before records took them: the older hub may
// have accepted one that the record cannot tell of, so it is never dropped, only kept.
func (c *Checks) mayFileOld(ctx context.Context, r *reaction.Record, of *taskmodel.ReviewRun, comment bson.ObjectID, over, retired bool) (file, wait bool, err error) {
	if retired {
		logctx.L(ctx, c.Log).Warn("follow-ups of an old review answer kept for a person: its comment lists them",
			zap.String("comment", comment.Hex()), zap.String("task", r.TaskID.Hex()))
		return false, true, nil
	}
	if !over && !of.Late {
		return false, true, nil
	}
	file, err = c.Records.AnswerLate(ctx, of.Record, of.Run, comment)
	return file, !file, err
}
