package wire

import (
	"context"
	"fmt"
	"slices"

	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/followup"
	taskmodel "iamhero.dev/internal/task/model"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/mg"
)

// Checks stores the verdict of a check run (check@v1), which has no record and names no
// commit, by the rules of review_task. It is a Reviewer of the runner service.
type Checks struct {
	Coverage followup.Lookup
	Comments interface {
		ListByTask(ctx context.Context, taskID string) ([]*taskmodel.Comment, error)
		CreateReview(ctx context.Context, taskID string, r *taskmodel.Review) (*taskmodel.Comment, error)
	}
	Marks   ReviewMarks
	Records ReviewRecords // only for the follow-ups of asked reviews
	Tasks   interface {
		GetByID(ctx context.Context, id string) (*taskmodel.Task, error)
	}
	FollowUps FollowUps
	Log       *zap.Logger
	Turns     reaction.Turns // nil: see reaction.InTurn
}

// ReviewMarks lists the stored reviews with follow-ups to file, and records on one the
// task that has them now.
type ReviewMarks interface {
	Unfiled(ctx context.Context) ([]*taskmodel.Comment, error)
	SetReviewFollowUpTask(ctx context.Context, id bson.ObjectID, key string) error
	SetReviewFiled(ctx context.Context, id bson.ObjectID, key, body string) error
}

// ReviewRecords are the records of the asked reviews.
type ReviewRecords interface {
	Get(ctx context.Context, id bson.ObjectID) (*reaction.Record, error)
	AnswerLate(ctx context.Context, id, runID, comment bson.ObjectID) (bool, error)
	reaction.ByTask
}

// FollowUps files the findings of a verdict into the task that collects them.
type FollowUps interface {
	FileVerdict(ctx context.Context, t *taskmodel.Task, verdict, sha string, points []taskmodel.ReviewPoint) (string, error)
}

// NewChecks builds it for the hub.
func NewChecks(ses *mg.Session, tasks task.Service, comments task.CommentService, rdb *redis.Client, baseURL string, log *zap.Logger) *Checks {
	return &Checks{Coverage: taskstore.NewMongoStorage(ses, log).FindCoverage, Records: reaction.NewStore(ses), Comments: comments, Marks: taskstore.NewCommentMongoStorage(ses, log), Tasks: tasks, FollowUps: followUps(ses, tasks, rdb, baseURL, log), Log: log}
}

// CreateReview settles r and stores it: r is changed, so the caller sees the verdict
// that counts. The verdict is stored first and its follow-ups are filed after it, so no
// follow-up task is made for a verdict that was never stored. The comment keeps all of
// them until they are filed: when that fails here, or the hub stops, FilePending does it
// later. The runner is told that the verdict was stored, for a post again would store it twice.
func (c *Checks) CreateReview(ctx context.Context, taskID string, r *taskmodel.Review) (*taskmodel.Comment, error) {
	id, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, errx.Validation("invalid task id")
	}
	var stored *taskmodel.Comment
	var points []taskmodel.ReviewPoint
	err = reaction.InTurn(ctx, c.Turns, id, func(ctx context.Context) error {
		stored, points, err = c.store(ctx, taskID, id, r)
		return err
	})
	if err != nil || len(points) == 0 {
		return stored, err
	}
	filed := *r
	key, ferr := c.file(followup.Protect(ctx, r), taskID, stored.ID, "", points)
	if ferr == nil {
		filed.ApplyFiled(points)
		filed.MarkFiled(key)
		ferr = c.record(taskmodel.WithFiledWork(ctx, points), stored.ID, key, filed.CommentMarkdown())
	}
	if ferr != nil {
		logctx.L(ctx, c.Log).Warn("the follow-ups of a stored check are filed later", zap.String("task", taskID), zap.Int("points", len(points)), zap.Error(ferr))
	} else {
		*r = filed
		r.Unfiled = nil
	}
	return stored, nil
}

// store counts r, stores it and returns what is left to file. A run that posts again
// gets the verdict that is there.
func (c *Checks) store(ctx context.Context, taskID string, id bson.ObjectID, r *taskmodel.Review) (*taskmodel.Comment, []taskmodel.ReviewPoint, error) {
	saved, err := reaction.Snapshot(ctx, c.Records, id)
	if err != nil {
		return nil, nil, err
	}
	comments, err := c.Comments.ListByTask(ctx, taskID)
	if err != nil {
		return nil, nil, fmt.Errorf("load the verdicts: %w", err)
	}
	if own := taskmodel.FilingID(ctx); !own.IsZero() {
		for _, have := range comments {
			if have.ID == own && have.Review != nil {
				*r = *have.Review
				return have, nil, nil
			}
		}
	}
	history, err := reaction.WithSaved(ctx, saved, id, comments)
	if err != nil {
		return nil, nil, err
	}
	r.Round = taskmodel.ReviewsBefore(history, bson.NilObjectID) + 1
	if err = r.Normalize(); err != nil {
		return nil, nil, errx.Validation(err.Error())
	}
	r.LeavesBack(taskmodel.VerdictsNow(history, ""), "", "") // all runs post under one name
	if followup.NeedsLookup(r) {
		t, e := c.Tasks.GetByID(ctx, taskID)
		if e != nil {
			return nil, nil, e
		}
		if e = followup.Resolve(ctx, t, r, c.Coverage, true, c.Log); e != nil {
			return nil, nil, e
		}
	}
	points := r.ToFile(0)
	r.Unfiled = slices.Clone(points)
	stored, err := c.Comments.CreateReview(ctx, taskID, r)
	return stored, points, err
}

// file puts points into the follow-up task under the id of their review and returns its key.
func (c *Checks) file(ctx context.Context, taskID string, review bson.ObjectID, sha string, points []taskmodel.ReviewPoint) (string, error) {
	t, err := c.Tasks.GetByID(ctx, taskID)
	if err != nil {
		return "", fmt.Errorf("load the task: %w", err)
	}
	key, err := c.FollowUps.FileVerdict(ctx, t, review.Hex(), sha, points)
	if err != nil {
		return "", fmt.Errorf("file the points as follow-ups: %w", err)
	}
	return key, nil
}

// record writes the task of the follow-ups on their review, and body as its text unless "".
func (c *Checks) record(ctx context.Context, review bson.ObjectID, key, body string) error {
	var err error
	if body == "" {
		err = c.Marks.SetReviewFollowUpTask(ctx, review, key)
	} else {
		err = c.Marks.SetReviewFiled(ctx, review, key, body)
	}
	if err != nil {
		return fmt.Errorf("record the follow-up task: %w", err)
	}
	return nil
}
