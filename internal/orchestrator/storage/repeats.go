package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// NoResult implements orchestrator.RunFacts.
func (f *Facts) NoResult(ctx context.Context, projectID, taskID bson.ObjectID, limit int) (int, error) {
	cur, err := f.own.Find(ctx, ofProject(ctx, projectID, bson.E{Key: fieldTask, Value: taskID}, bson.E{Key: "role", Value: model.RoleExecutor}),
		options.Find().SetSort(bson.D{{Key: "at", Value: -1}}).SetLimit(int64(limit)))
	if err != nil {
		return 0, fmt.Errorf("find the last runs of a task: %w", err)
	}
	var last []model.Run
	if err = cur.All(ctx, &last); err != nil {
		return 0, fmt.Errorf("decode the last runs of a task: %w", err)
	}
	if len(last) < limit {
		return len(last), nil
	}
	ids := make([]bson.ObjectID, len(last))
	for i := range last {
		ids[i] = last[i].RunID
	}
	rows, err := find[runnermodel.Run](ctx, f.runs, bson.D{{Key: fieldID, Value: bson.D{{Key: opIn, Value: ids}}}}, "live", "handedOver", runnermodel.LimitField, "state")
	if err != nil {
		return 0, err
	}
	useful, atLimit := map[bson.ObjectID]bool{}, map[bson.ObjectID]bool{}
	for i := range rows {
		useful[rows[i].ID] = rows[i].Live || rows[i].HandedOver
		atLimit[rows[i].ID] = rows[i].EndedAtLimit()
	}
	changed, err := f.changedAt(ctx, taskID, last[len(last)-1].At)
	if err != nil {
		return 0, err
	}
	n := 0
	for i := range last {
		if useful[last[i].RunID] || !last[i].At.After(changed) {
			break
		}
		if atLimit[last[i].RunID] {
			continue
		}
		n++
	}
	return n, nil
}

// changedAt is when somebody last did something on the task that can make the
// next run go another way: a person or an agent of theirs, not a run and not
// iamhero itself.
func (f *Facts) changedAt(ctx context.Context, taskID bson.ObjectID, since time.Time) (time.Time, error) {
	var at time.Time
	news := func(when time.Time, authorType, name string) {
		if when.After(at) && authorType != string(actor.TypeSystem) && name != string(actor.TypeSystem) && !actor.IsRunName(name) {
			at = when
		}
	}
	tasks, err := find[taskmodel.Task](ctx, f.tasks, bson.D{{Key: fieldID, Value: taskID}}, "statusHistory", "tagHistory", "linkHistory", "scenarioHistory", "questions.answeredAt", "questions.answeredWith", "editedAt")
	if err != nil {
		return at, err
	}
	for i := range tasks {
		t := &tasks[i]
		if t.EditedAt != nil {
			news(*t.EditedAt, "", "")
		}
		for i := range t.StatusHistory {
			if c := &t.StatusHistory[i]; !c.Auto {
				news(c.ChangedAt, c.ActorType, c.ActorName)
			}
		}
		for _, c := range t.TagHistory {
			news(c.At, "", c.By)
		}
		for _, c := range t.LinkHistory {
			news(c.At, "", c.By)
		}
		for _, c := range t.ScenarioHistory {
			news(c.At, "", c.By)
		}
		for i := range t.Questions {
			if q := &t.Questions[i]; q.AnsweredAt != nil && q.AnsweredWith != taskmodel.AnswerMoot {
				news(*q.AnsweredAt, "", "")
			}
		}
	}
	after := bson.D{{Key: opGte, Value: since}}
	comments, err := find[taskmodel.Comment](ctx, f.comments, bson.D{{Key: fieldTask, Value: taskID}, {Key: "deletedAt", Value: nil}, {Key: fieldCreated, Value: after}}, fieldCreated, "authorType", "authorName")
	if err != nil {
		return at, err
	}
	for i := range comments {
		news(comments[i].CreatedAt, comments[i].AuthorType, comments[i].AuthorName)
	}
	texts, err := find[taskmodel.DescriptionChange](ctx, f.texts, bson.D{{Key: fieldTask, Value: taskID}, {Key: "changedAt", Value: after}}, "changedAt", "authorType", "authorName")
	for i := range texts {
		news(texts[i].ChangedAt, texts[i].AuthorType, texts[i].AuthorName)
	}
	return at, err
}
