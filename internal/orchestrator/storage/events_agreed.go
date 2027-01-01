package storage

import (
	"context"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// agreedAsked finds the tasks held by a question although two models agreed on a decision
// before it was asked. That agreement cannot answer it, so a new round has to. One event names
// every such question of the task.
func (e *Events) agreedAsked(ctx context.Context, b *board) ([]model.Event, error) {
	var ids []bson.ObjectID
	for i := range b.tasks {
		if t := &b.tasks[i]; t.Status == taskmodel.StatusHold && slices.ContainsFunc(t.Questions, forModels) {
			ids = append(ids, t.ID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := findWith[taskmodel.Comment](ctx, e.comments, bson.D{
		{Key: fieldTask, Value: bson.D{{Key: opIn, Value: ids}}}, {Key: "type", Value: taskmodel.CommentDecision}, {Key: "deletedAt", Value: nil},
	}, options.Find().SetSort(bson.D{{Key: fieldCreated, Value: 1}, {Key: fieldID, Value: 1}}), fieldTask, fieldCreated, "type", "authorID", "authorType", "authorName", "mergedFrom", "body")
	if err != nil {
		return nil, err
	}
	of := map[bson.ObjectID][]*taskmodel.Comment{}
	for i := range rows {
		of[rows[i].TaskID] = append(of[rows[i].TaskID], &rows[i])
	}
	var out []model.Event
	for i := range b.tasks {
		t := &b.tasks[i]
		if of[t.ID] == nil {
			continue
		}
		var named []string
		var since time.Time
		for j := range t.Questions {
			if q := &t.Questions[j]; forModels(*q) && t.AskedAfterAgreement(of[t.ID], q) {
				named, since = append(named, q.ID), q.AskedAt
			}
		}
		if len(named) > 0 {
			out = append(out, model.Event{Kind: model.EventAgreedAsked, At: since, TaskKey: t.Key, Detail: strings.Join(named, " and ")})
		}
	}
	return out, nil
}

// forModels: q is with the owner, and two models could have settled it.
func forModels(q taskmodel.Question) bool { //nolint:gocritic // for slices.ContainsFunc
	return q.WaitsForOwner() && (q.OwnerHands == "" || q.Disputed()) && !q.IsSplitProposal() && len(q.Commits) == 0 && q.Publish == nil
}
