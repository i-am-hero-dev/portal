package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

// Settling implements agentmsg.Assignments. The areas of the caller's key do not matter, as
// in MarkAssignmentsSeen: the caller has the messages already.
func (s *MongoStorage) Settling(ctx context.Context, messageIDs []bson.ObjectID, now time.Time) ([]bson.ObjectID, error) {
	ids := make([]string, len(messageIDs)) // as Assignment.MessageID spells them
	for i, id := range messageIDs {
		ids[i] = id.Hex()
	}
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, bson.D{
		{Key: fieldAssignmentExpires, Value: bson.D{{Key: "$gt", Value: now}}}, // the index of the tasks handed out
		{Key: "assignment.messageID", Value: bson.D{{Key: "$in", Value: ids}}},
	}))
	if err != nil {
		return nil, fmt.Errorf("find the steps of messages: %w", err)
	}
	var tasks []model.Task
	if err = cur.All(ctx, &tasks); err != nil {
		return nil, fmt.Errorf("read the steps of messages: %w", err)
	}
	var out []bson.ObjectID
	for i := range tasks {
		if !tasks[i].Settling(now) {
			continue
		}
		id, err := bson.ObjectIDFromHex(tasks[i].Assignment.MessageID)
		if err != nil {
			return nil, fmt.Errorf("the message id of an assignment: %w", err)
		}
		out = append(out, id)
	}
	return out, nil
}
