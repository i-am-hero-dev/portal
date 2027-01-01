package storage

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
)

// Letters: what the owner of the orchestrator wrote to it. It is kept by project, so a new
// session reads what the one before it was not told; another owner never gets it.
// They come in the order of their storing: how many runs carry them depends on it.
func (e *Events) Letters(ctx context.Context, q *orchestrator.EventQuery) ([]model.Event, error) {
	of := *q
	if !q.LettersSince.IsZero() {
		of.Since = q.LettersSince
	}
	rows, err := findWith[agentmsg.Message](ctx, e.messages, bson.D{
		{Key: fieldProject, Value: q.ProjectID}, {Key: "ownerID", Value: q.Owner}, {Key: "kind", Value: agentmsg.KindOrchestrator}, {Key: fieldCreated, Value: during(&of)},
	}, options.Find().SetSort(bson.D{{Key: fieldCreated, Value: 1}, {Key: fieldID, Value: 1}}), "fromSession", "by", "text", fieldCreated)
	out := make([]model.Event, len(rows))
	for i := range rows {
		m := &rows[i]
		out[i] = model.Event{Kind: model.EventMessage, At: m.CreatedAt, SessionID: m.FromSession, Detail: m.ID.Hex(), Text: m.Text, By: m.By}
	}
	return out, err
}
