package endcause

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// Messages reads the message under an id, see agentmsg.Storage.
type Messages interface {
	Bar(ctx context.Context, id bson.ObjectID, sessionID string, now time.Time) (*agentmsg.Message, error)
}

// Hold implements task.MessageHold.
type Hold struct{ Messages Messages }

// Until implements task.MessageHold.
func (h Hold) Until(ctx context.Context, end *taskmodel.AssignmentEnd) (time.Time, error) {
	if end.How != taskmodel.EndExpired && end.How != taskmodel.EndRefused || end.MessageID == "" {
		return time.Time{}, nil
	}
	id, err := bson.ObjectIDFromHex(end.MessageID)
	if err != nil {
		return time.Time{}, fmt.Errorf("the message id of the ended assignment: %w", err)
	}
	now := utc.Now()
	msg, err := h.Messages.Bar(ctx, id, end.SessionID, now)
	if err != nil || msg.Barrier {
		return time.Time{}, err
	}
	// Who the session is does not change whether the message can still arrive.
	if cause, until := Of(end, msg, false, now); cause == Pending {
		return until, nil
	}
	return time.Time{}, nil
}
