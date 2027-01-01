package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/zap"

	"iamhero.dev/internal/seed"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// MootSplitQuestions closes, as moot, the open "Split it into subtasks?"
// questions of tasks that no longer need them: tasks already done or
// cancelled, and tasks that have subtasks. The service now does this itself
// when a task is closed or gets a subtask; this clears the ones left over from
// before, which would otherwise stay open on the owner's list for good.
//
// Only questions the system asked (their ref starts with the split prefix) are
// touched, and only open ones, so an owner's answer is never overwritten and a
// re-run changes nothing.
func MootSplitQuestions(session *mg.Session, log *zap.Logger) seed.Migration {
	return seed.Migration{
		Version:     34,
		Description: "close the open tier split questions of closed tasks and tasks with subtasks as moot",
		Up: func(ctx context.Context) error {
			tasks := session.Collection("tasks")
			open := bson.D{
				{Key: "answeredAt", Value: nil},
				{Key: "ref", Value: bson.D{{Key: "$regex", Value: "^" + model.SplitRefPrefix}}},
			}
			set := bson.D{{Key: "$set", Value: bson.D{
				{Key: "questions.$[q].answer", Value: "Moot: the task is closed or has subtasks."},
				{Key: "questions.$[q].answeredWith", Value: model.AnswerMoot},
				{Key: "questions.$[q].answeredAt", Value: utc.Now()},
			}}}
			withOpen := bson.D{{Key: "questions", Value: bson.D{{Key: "$elemMatch", Value: open}}}}
			opts := options.UpdateMany().SetArrayFilters([]any{bson.D{
				{Key: "q.answeredAt", Value: nil},
				{Key: "q.ref", Value: bson.D{{Key: "$regex", Value: "^" + model.SplitRefPrefix}}},
			}})

			closed, err := tasks.UpdateMany(ctx, andFilter(withOpen, bson.D{{Key: "status", Value: bson.D{{Key: "$in", Value: bson.A{model.StatusDone, model.StatusCancelled}}}}}), set, opts)
			if err != nil {
				return fmt.Errorf("close split questions of closed tasks: %w", err)
			}
			parents, err := tasks.Distinct(ctx, "parentTaskID", bson.D{{Key: "parentTaskID", Value: bson.D{{Key: "$ne", Value: nil}}}, {Key: "deletedAt", Value: nil}}).Raw()
			if err != nil {
				return fmt.Errorf("find tasks with subtasks: %w", err)
			}
			ids, err := bson.Raw(parents).Values()
			if err != nil {
				return fmt.Errorf("read parent ids: %w", err)
			}
			list := make(bson.A, 0, len(ids))
			for _, v := range ids {
				var id bson.ObjectID
				if err = v.Unmarshal(&id); err == nil {
					list = append(list, id)
				}
			}
			withSubs, err := tasks.UpdateMany(ctx, andFilter(withOpen, bson.D{{Key: "_id", Value: bson.D{{Key: "$in", Value: list}}}}), set, opts)
			if err != nil {
				return fmt.Errorf("close split questions of tasks with subtasks: %w", err)
			}
			log.Info("moot split questions migration done", zap.Int64("closedTasks", closed.ModifiedCount), zap.Int64("tasksWithSubtasks", withSubs.ModifiedCount))
			return nil
		},
	}
}

func andFilter(a, b bson.D) bson.D {
	return bson.D{{Key: "$and", Value: bson.A{a, b}}}
}
