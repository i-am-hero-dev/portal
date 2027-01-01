package model_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// A back on a report is read by no rule about commits.
func TestReportBack_IsAboutNoCommit(t *testing.T) {
	const sha = "1111111111111111111111111111111111111111"
	start := time.Date(2030, 1, 1, 10, 0, 0, 0, time.UTC)
	at := func(n int) time.Time { return start.Add(time.Duration(n) * time.Minute) }
	handed := &model.Comment{CreatedAt: at(1), Report: &model.Report{State: model.ReportReadyForReview, Commits: []model.CommitRef{{SHA: sha}}}}
	ok := &model.Comment{CreatedAt: at(2), Review: &model.Review{Verdict: model.ReviewOK, SHA: sha}}
	back := &model.Comment{CreatedAt: at(3), Review: &model.Review{Verdict: model.ReviewBack, Report: bson.NewObjectID()}}
	comments := []*model.Comment{handed, ok, back}

	has, unanswered := model.HasOK(comments, sha, nil, false)
	assert.True(t, has)
	assert.Empty(t, unanswered)
	assert.False(t, model.Ended(comments, ok, sha))
	assert.Same(t, ok, model.StandingVerdict(comments, sha, false, false))
	assert.Equal(t, sha, model.ReviewedCommit(comments))
}

// An ok of a report never stands in for the review of a commit reported before it.
func TestReportToReview_ACommitStillWaits(t *testing.T) {
	handed := &model.Comment{ID: bson.NewObjectID(), Report: &model.Report{State: model.ReportReadyForReview, Commits: []model.CommitRef{{SHA: "1111111111111111111111111111111111111111"}}}}
	note := &model.Comment{ID: bson.NewObjectID(), CreatedAt: time.Unix(60, 0), Report: &model.Report{State: model.ReportReadyForReview}}
	assert.Nil(t, model.ReportToReview([]*model.Comment{handed, note}))
}
