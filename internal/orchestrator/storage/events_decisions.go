package storage

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// addDecisions names on every event of a task the decision that waits there for
// the other model. All of them, because a run that is told of a hand-over as well
// starts the review, and one that skipped the decision is told again.
func (e *Events) addDecisions(ctx context.Context, projectID bson.ObjectID, events []model.Event) error {
	keys := []string{}
	for i := range events {
		if k := events[i].TaskKey; k != "" && !taskmodel.IsClosed(events[i].Status) {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	tasks, err := find[taskmodel.Task](ctx, e.tasks, bson.D{{Key: "key", Value: bson.D{{Key: opIn, Value: keys}}}, {Key: fieldProject, Value: projectID}, {Key: "deletedAt", Value: nil}}, "key", "questions.positions.commentID", "questions.answeredWith", "heldBy", "promptHolds", "status")
	if err != nil || len(tasks) == 0 {
		return err
	}
	ids := make([]bson.ObjectID, len(tasks))
	for i := range tasks {
		ids[i] = tasks[i].ID
	}
	rows, err := findWith[taskmodel.Comment](ctx, e.comments, bson.D{
		{Key: fieldTask, Value: bson.D{{Key: opIn, Value: ids}}}, {Key: "type", Value: bson.D{{Key: opIn, Value: bson.A{taskmodel.CommentDecision, taskmodel.CommentReview}}}}, {Key: "deletedAt", Value: nil},
	}, options.Find().SetSort(bson.D{{Key: fieldCreated, Value: 1}, {Key: fieldID, Value: 1}}), fieldTask, fieldCreated, "type", "authorID", "authorType", "authorName", "mergedFrom", "body")
	if err != nil {
		return err
	}
	of := map[bson.ObjectID][]*taskmodel.Comment{}
	for i := range rows {
		of[rows[i].TaskID] = append(of[rows[i].TaskID], &rows[i])
	}
	open := map[string]*model.Undecided{}
	for i := range tasks {
		if c, waits := tasks[i].AskedDecision(of[tasks[i].ID]); c != nil {
			by := taskmodel.CommentModel(c)
			if c.AuthorID == taskmodel.ReviewLimitAuthor {
				by = "iamhero"
			}
			open[tasks[i].Key] = &model.Undecided{CommentID: c.ID.Hex(), By: by, Waits: waits}
		}
	}
	for i := range events {
		events[i].Undecided = open[events[i].TaskKey]
	}
	return nil
}
