package task

import (
	"cmp"
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// HandBackGate refuses the move of a task to review while a back on its head stands.
type HandBackGate interface {
	CheckHandBack(ctx context.Context, t *model.Task, next *model.Report) error
}

// BackNotFixedError refuses a hand-over of the commit that the newest back was given on.
type BackNotFixedError struct{ SHA string }

func (e *BackNotFixedError) Error() string {
	return "the back of " + e.SHA + " is not fixed: push the fix first " +
		"(nothing to commit: close its pull request and report with no_code)"
}

// Unwrap makes errx see a Validation.
func (e *BackNotFixedError) Unwrap() error { return errx.Validation(e.Error()) }

// AmbiguousCommitError refuses a hand-over that names a commit by a prefix of two.
type AmbiguousCommitError struct{ SHA string }

func (e *AmbiguousCommitError) Error() string {
	return "commit " + e.SHA + " fits more than one commit of this task: report its full 40-character id"
}

// Unwrap makes errx see a Validation.
func (e *AmbiguousCommitError) Unwrap() error { return errx.Validation(e.Error()) }

// BackGate is the HandBackGate over the stored reviews and pull requests.
type BackGate struct {
	Comments commentLister
	Heads    OpenHeads // nil = no pull requests here
	History  func(ctx context.Context, taskID string) ([]*model.DescriptionChange, error)
}

// CheckHandBack implements HandBackGate. next is the report that is not stored yet.
func (g *BackGate) CheckHandBack(ctx context.Context, t *model.Task, next *model.Report) error {
	// Somebody who is no agent is held only by an open pull request: a merge needs no report.
	agent := actor.FromContext(ctx, tenant.Get(ctx)).Type == actor.TypeAgent
	back, sha, err := g.unfixed(ctx, t, next, next == nil && !agent)
	if err != nil || back == nil {
		return err
	}
	return &BackNotFixedError{SHA: sha}
}

// unfixed is model.UnfixedBack of t; none also when the task asks for something else now.
func (g *BackGate) unfixed(ctx context.Context, t *model.Task, next *model.Report, openOnly bool) (*model.Comment, string, error) {
	comments, err := g.Comments.ListByTask(ctx, t.ID.Hex())
	if err != nil {
		return nil, "", fmt.Errorf("read the reviews of %s: %w", t.Key, err)
	}
	if last, _, _ := model.LastVerdict(model.OwnComments(comments)); last == nil || last.Review.Verdict != model.ReviewBack {
		return nil, "", nil // the pull requests are read only for a back
	}
	var heads map[bson.ObjectID]model.PullHeads
	if g.Heads != nil {
		if heads, err = g.Heads.OpenHeads(ctx, []bson.ObjectID{t.ID}); err != nil {
			return nil, "", fmt.Errorf("read the pull requests of %s: %w", t.Key, err)
		}
	}
	if openOnly && len(heads[t.ID].Last) == 0 {
		return nil, "", nil
	}
	if next != nil { // before the back is found answered: its commit may be the replaced one
		if s := model.AmbiguousCommit(comments, heads[t.ID], next.Commits); s != "" {
			return nil, "", &AmbiguousCommitError{SHA: s}
		}
	}
	back, sha := model.UnfixedBack(comments, heads[t.ID].Last, next)
	// A back without a commit of its own refuses nothing: sha is then that of an earlier report.
	if back == nil || cmp.Or(back.Review.SHA, back.Review.TakesBack) == "" || heads[t.ID].MergedPast(sha) {
		return nil, "", nil
	}
	edits, err := g.History(ctx, t.ID.Hex())
	if err != nil {
		return nil, "", fmt.Errorf("edits of %s: %w", t.Key, err)
	}
	if model.SpecChangedAfter(back, t, edits) != nil {
		return nil, "", nil
	}
	return back, sha, nil
}

// HistoryOf reads the edits of a task straight from their storage.
func HistoryOf(s DescriptionHistoryStorage) func(context.Context, string) ([]*model.DescriptionChange, error) {
	return func(ctx context.Context, taskID string) ([]*model.DescriptionChange, error) {
		id, err := bson.ObjectIDFromHex(taskID)
		if err != nil {
			return nil, ErrTaskNotFound
		}
		return s.FindByTaskID(ctx, id)
	}
}

type (
	storedComments interface {
		FindByTaskID(ctx context.Context, taskID bson.ObjectID) ([]*model.Comment, error)
	}
	commentsByID struct{ storedComments }
)

// CommentsOf reads the comments of a task straight from their storage.
func CommentsOf(s storedComments) commentLister { return commentsByID{s} }

func (c commentsByID) ListByTask(ctx context.Context, taskID string) ([]*model.Comment, error) {
	id, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, ErrTaskNotFound
	}
	return c.FindByTaskID(ctx, id)
}
