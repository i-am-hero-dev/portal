package storage

import (
	"context"
	"strconv"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/task/model"
)

// DeclineAssignment implements task.HandoffStorage.
func (s *MongoStorage) DeclineAssignment(ctx context.Context, taskID bson.ObjectID, d *model.Decline) (bool, error) {
	filter := append(openTask(taskID),
		bson.E{Key: fieldAssignmentID, Value: d.Assignment},
		bson.E{Key: fieldAssignmentExpires, Value: bson.D{{Key: "$gt", Value: d.At}}},
		bson.E{Key: "questions." + strconv.Itoa(d.Asked), Value: bson.D{{Key: opExists, Value: false}}}, // none was added
		bson.E{Key: "$and", Value: bson.A{
			notHeld(claimField, fieldClaimExpires, d.At),
			bson.D{{Key: "status", Value: bson.D{{Key: opNotIn, Value: bson.A{model.StatusHold, model.StatusReview}}}}},
		}})
	how := model.EndDeclined // the flag in the refusal and the way the assignment ended
	if d.Silent {
		how = model.EndSilent
	}
	fields := []bson.E{{Key: how, Value: true}}
	if d.Comment != nil {
		fields = append(fields, bson.E{Key: "comment", Value: *d.Comment})
	}
	return s.updateMatched(ctx, "decline assignment", filter, mongo.Pipeline{
		{{Key: "$set", Value: append(refusing(d.At, fields...), bson.E{Key: lastEndField, Value: keepEnd(how, d.At)})}},
		{{Key: opUnset, Value: assignmentField}},
	})
}

// notRefused matches a task that the session did not give back after (op $gt), or at or after
// ($gte), since.
func notRefused(sessionID, op string, since time.Time) bson.E {
	refused := bson.D{{Key: "$elemMatch", Value: bson.D{{Key: "sessionID", Value: sessionID}, {Key: "at", Value: bson.D{{Key: op, Value: since}}}}}}
	return bson.E{Key: "refusals", Value: bson.D{{Key: "$not", Value: refused}}}
}
