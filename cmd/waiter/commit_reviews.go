package main

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	orchsvc "iamhero.dev/internal/orchestrator/service"
	"iamhero.dev/internal/runner"
	runnersvc "iamhero.dev/internal/runner/service"
	runnerstore "iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/internal/taskread"
	tierwire "iamhero.dev/internal/tasktier/wire"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/mg"
)

// runEnded is told of a run that is over.
type runEnded = func(ctx context.Context, tenantID string, runID bson.ObjectID) error

// newCommitReviewEnds frees the task of a hosted review that gave no verdict.
func newCommitReviewEnds(ctx context.Context, ses *mg.Session, tasks *taskstore.MongoStorage, orch *orchsvc.Service, pub event.Publisher, log *zap.Logger) (runEnded, error) {
	reader, err := newTextGate(ctx, ses, tasks, orch, pub, log)
	if err != nil {
		return nil, err
	}
	return commitReviewEnds(runnerstore.NewRunStorage(ses), runnerstore.NewSessionStore(ses), tasks, tasks, tasks, taskstore.NewCommentMongoStorage(ses, log), reader, pub, log)
}

// textFinisher writes what is missing of the saved answer of a text review.
type textFinisher interface {
	Finish(ctx context.Context, t *taskmodel.Task) (note string, err error)
}

// commitReviewEnds puts newCommitReviewEnds together over its stores.
func commitReviewEnds(runs runner.RunStorage, trail runnersvc.EndTrail, tasks task.Storage, holds task.HandoffStorage, texts task.ReadingStorage,
	written task.ReviewedComments, reader textFinisher, pub event.Publisher, log *zap.Logger,
) (runEnded, error) {
	comments, err := tasksvc.NewCommentService(tasksvc.CommentConfig{
		Storage: written, TaskStorage: tasks, Publisher: pub, Logger: log,
	})
	if err != nil {
		return nil, fmt.Errorf("comments of commit reviews: %w", err)
	}
	return (&runnersvc.CommitReviewEnds{
		Runs: runs, Trail: trail, Tasks: tasks, Written: written, Reviews: tasksvc.NewHandoffService(holds, written, pub, nil, log), // ends reviews only
		Readings: tasksvc.NewReadingService(texts, pub, log),
		FinishReading: func(ctx context.Context, t *taskmodel.Task) error {
			note, ferr := reader.Finish(actor.Set(ctx, actor.Actor{ID: "hosted#" + t.Reading.SessionID, Name: "review of " + t.Key, Type: actor.TypeAgent}), t)
			if note != "" {
				log.Info("the answer of a text review is finished", zap.String("task", t.Key), zap.String("tier", note))
			}
			return ferr
		},
		Comment: commentOnce(comments.CreateWithID),
	}).RunEnded, nil
}

// commentOnce writes the comment with this id. That it is there already is no error: the
// end of a run is told by several at once.
func commentOnce(create func(ctx context.Context, id bson.ObjectID, taskID, body, kind string) (*taskmodel.Comment, error)) func(context.Context, bson.ObjectID, bson.ObjectID, string) error {
	return func(ctx context.Context, id, taskID bson.ObjectID, text string) error {
		if _, err := create(ctx, id, taskID.Hex(), text, taskmodel.CommentSystem); err != nil && !errors.Is(err, task.ErrCommentExists) {
			return err
		}
		return nil
	}
}

// newTextGate builds the review of a task's text before its first hand-out.
func newTextGate(ctx context.Context, ses *mg.Session, tasks *taskstore.MongoStorage, orch *orchsvc.Service, pub event.Publisher, log *zap.Logger) (*taskread.Service, error) {
	comments, err := tasksvc.NewCommentService(tasksvc.CommentConfig{Storage: taskstore.NewCommentMongoStorage(ses, log), TaskStorage: tasks, Publisher: pub, Logger: log})
	if err != nil {
		return nil, fmt.Errorf("comments of text reviews: %w", err)
	}
	tiers, err := tierwire.Build(ctx, ses, true, log)
	if err != nil {
		return nil, fmt.Errorf("tiers of text reviews: %w", err)
	}
	return taskread.New(taskread.Config{Readings: tasksvc.NewReadingService(tasks, pub, log), Tasks: tasksByID{tasks}, Tiers: tiers, Comments: comments, On: orch.On})
}

// tasksByID reads a task for the gate of its text.
type tasksByID struct{ s *taskstore.MongoStorage }

func (t tasksByID) GetByID(ctx context.Context, id string) (*taskmodel.Task, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, fmt.Errorf("task id %q: %w", id, err)
	}
	return t.s.FindByID(ctx, oid)
}

// both tells each, also when the other failed: the run is told again then, and
// each can be told twice. The review goes first, so that the orchestrator it
// may wake finds the task free.
func both(first, second runEnded) runEnded {
	return func(ctx context.Context, tenantID string, runID bson.ObjectID) error {
		return errors.Join(first(ctx, tenantID, runID), second(ctx, tenantID, runID))
	}
}
