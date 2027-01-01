package service

import (
	"context"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/errx"
)

// MaxSeenIDs bounds one read confirmation.
const MaxSeenIDs = 100

// MarkSeen records that the session received the messages (its hook found
// their ids in the transcript). Ids of other sessions' messages are
// ignored; the count says how many changed.
func (s *Service) MarkSeen(ctx context.Context, sessionID string, ids []string) (int, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || len(sessionID) > maxSessionIDLen {
		return 0, errx.Validation("session_id is required")
	}
	if len(ids) == 0 || len(ids) > MaxSeenIDs {
		return 0, errx.Validation("ids must list 1 to 100 message ids")
	}
	oids := make([]bson.ObjectID, 0, len(ids))
	for _, id := range ids {
		oid, err := bson.ObjectIDFromHex(id)
		if err != nil {
			return 0, errx.Validation("invalid message id " + id)
		}
		oids = append(oids, oid)
	}
	// The assignment first: once this call says yes, nobody takes the task from the
	// session. When either write fails the hook sends the ids again.
	now := s.now()
	if s.cfg.Assignments != nil {
		own, err := s.cfg.Storage.DirectOf(ctx, sessionID, oids)
		if err != nil {
			return 0, err
		}
		if len(own) > 0 {
			if err = s.cfg.Assignments.MarkAssignmentsSeen(ctx, sessionID, own, now); err != nil {
				return 0, err
			}
		}
	}
	n, err := s.cfg.Storage.MarkSeen(ctx, sessionID, oids, now)
	return int(n), err
}
