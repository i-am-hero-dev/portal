//go:build integration

package storage_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/storage"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// A session that has read its message may be taking the task; one that is closed is not,
// whatever it had read.
func (s *AuthorSuite) TestSeen_NotOfAClosedSession() {
	now := utc.Now().Truncate(time.Millisecond)
	tid, ctx := s.tenant()
	_, err := s.ses.Collection("agent_sessions").InsertOne(ctx, bson.M{"tenantID": tid, "sessionID": "one", "endedAt": now, "channelSeenAt": now, "lastEventAt": now})
	s.Require().NoError(err)
	a := &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "one", AssignedAt: now, ExpiresAt: now.Add(time.Hour), SeenAt: &now}
	seen := func() bool {
		ok, err := storage.NewEvents(s.ses).Seen(ctx, a, []string{"one"}, now)
		s.Require().NoError(err)
		return ok
	}
	s.True(seen())
	_, err = s.ses.Collection("agent_sessions").UpdateOne(ctx, bson.M{"tenantID": tid, "sessionID": "one"}, bson.M{"$set": bson.M{"closed": true}})
	s.Require().NoError(err)
	s.False(seen())
}
