package task

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

type (
	// commentLister is the part of CommentService that ReviewRestorer needs.
	commentLister interface {
		ListByTask(ctx context.Context, taskID string) ([]*model.Comment, error)
	}
	// OpenHeads returns the ends of the tasks' own open pull requests.
	OpenHeads interface {
		OpenHeads(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID]model.PullHeads, error)
	}
	// StandingBacks tells whether a review that iamhero asked for sent the task back
	// and has no ok since.
	StandingBacks interface {
		BackStands(ctx context.Context, taskID bson.ObjectID) (bool, error)
	}
)

// ReviewRestorer puts a task back in review when an ok replaced the back that had
// moved it to in progress (model.Task.BackReplaced).
type ReviewRestorer struct {
	Tasks    updater
	Comments commentLister
	Heads    OpenHeads     // nil = no pull requests here
	Backs    StandingBacks // nil = no automatic reviews here
}

// Restore changes nothing when there is nothing to undo, and can be repeated.
// iamhero moves the task, not the reviewer: who hands a task over counts as an
// author of its work.
func (r *ReviewRestorer) Restore(ctx context.Context, id bson.ObjectID) (moved bool, err error) {
	ctx = actor.Set(ctx, actor.Actor{ID: "review-restored", Type: actor.TypeSystem, Name: "iamhero"})
	_, err = UpdateCompared(ctx, r.Tasks, id.Hex(), func(t *model.Task) (*UpdateInput, error) {
		if moved, err = r.replaced(ctx, t); err != nil || !moved {
			return nil, err
		}
		review, why := model.StatusReview, "an ok on the same commit replaced the back"
		return &UpdateInput{Status: &review, Reason: &why, RestoresReview: true}, nil
	})
	return moved && err == nil, err
}

func (r *ReviewRestorer) replaced(ctx context.Context, t *model.Task) (bool, error) {
	if status, _ := t.WorkMove(); status != model.StatusInProgress {
		return false, nil
	}
	var heads map[bson.ObjectID]model.PullHeads
	var err error
	if r.Heads != nil {
		if heads, err = r.Heads.OpenHeads(ctx, []bson.ObjectID{t.ID}); err != nil {
			return false, fmt.Errorf("read the pull requests of %s: %w", t.Key, err)
		}
	}
	comments, err := r.Comments.ListByTask(ctx, t.ID.Hex())
	if err != nil {
		return false, fmt.Errorf("read the reviews of %s: %w", t.Key, err)
	}
	replaced := t.BackReplaced(comments, heads[t.ID])
	if !replaced || r.Backs == nil {
		return replaced, nil
	}
	stands, err := r.Backs.BackStands(ctx, t.ID)
	if err != nil {
		return false, fmt.Errorf("read the automatic reviews of %s: %w", t.Key, err)
	}
	return !stands, nil
}
