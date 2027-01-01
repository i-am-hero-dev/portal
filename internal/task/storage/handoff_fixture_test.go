//go:build integration

package storage_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// The database judges by its own clock whether an assignment still runs, so this is now.
var handoffNow = utc.Now().Truncate(time.Millisecond)

func assignment(sid string, until time.Time) *model.Assignment {
	return &model.Assignment{ID: bson.NewObjectID(), SessionID: sid, ByID: "tok", AssignedAt: handoffNow, ExpiresAt: until}
}

func reviewHold(until time.Time) *model.ReviewHold {
	return &model.ReviewHold{ID: bson.NewObjectID(), SHA: "abc1234", Reviewer: "Opus", ByID: "tok", StartedAt: handoffNow, ExpiresAt: until}
}
