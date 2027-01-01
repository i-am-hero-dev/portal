//go:build integration

package storage_test

import (
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// Past the size guard the working set keeps the newest tasks, so a tenant
// with too many open tasks still sees its recent work in views and search.
func (s *TaskStorageSuite) TestWorkingSet_CapKeepsNewest() {
	const tid = "tenant-ws-cap"
	ctx := tenantCtx(tid)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	docs := make([]any, 0, 5001)
	for i := range 5001 {
		docs = append(docs, &model.Task{
			ID: bson.NewObjectID(), TenantID: tid, Key: fmt.Sprintf("WS-%d", i+1),
			Title: "t", Status: "todo", CreatedAt: start.Add(time.Duration(i) * time.Minute),
		})
	}
	_, err := s.ses.Collection("tasks").InsertMany(ctx, docs)
	s.Require().NoError(err)

	got, err := s.store.FindWorkingSet(ctx, time.Time{})
	s.Require().NoError(err)
	s.Len(got, 5000)
	for _, t := range got {
		s.NotEqual("WS-1", t.Key, "the oldest task is the one left out")
	}
}
