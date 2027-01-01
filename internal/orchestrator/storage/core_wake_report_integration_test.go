//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// A report added after the ok of the commits has no verdict yet: a free reviewer is told of it.
func TestWake_AReportAfterTheOKOfTheCode(t *testing.T) {
	const sha = "1111111111111111111111111111111111111111"
	r := newCoreReviewer(t)
	work := r.coreInReview("DEMO-2", r.now.Add(-3*time.Hour))
	r.reports(work, sha, r.now.Add(-3*time.Hour))
	said := func(ago time.Duration, field string, value bson.M) {
		r.insert("task_comments", bson.M{"_id": bson.NewObjectID(), "tenantID": r.tenant, "taskID": work.ID, "createdAt": r.now.Add(-ago), field: value})
	}
	said(2*time.Hour, "review", bson.M{"verdict": taskmodel.ReviewOK, "sha": sha})
	assert.Empty(t, r.turnEnds(), "the commit has its ok")

	said(time.Hour, "report", bson.M{"state": taskmodel.ReportReadyForReview})
	assert.Equal(t, "DEMO-2", r.turnEnds())

	heartbeat := func() {
		t.Helper()
		got := r.stuckAt(r.now.Add(time.Hour), "DEMO-1")["DEMO-2"]
		assert.Equal(t, model.EventUnreviewed, got.Kind)
		assert.True(t, got.ReportOnly, "it asks for a report review")
	}
	heartbeat()
	var newest taskmodel.Comment
	assert.NoError(t, r.ses.Collection("task_comments").FindOne(r.ctx, bson.M{"tenantID": r.tenant, "taskID": work.ID, "report.state": taskmodel.ReportReadyForReview, "report.commits": nil}).Decode(&newest))
	said(50*time.Minute, "review", bson.M{"verdict": taskmodel.ReviewBack, "report": newest.ID})
	said(40*time.Minute, "report", bson.M{"state": taskmodel.ReportReadyForReview})
	heartbeat()
}
