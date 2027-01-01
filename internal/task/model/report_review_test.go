package model_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

var reportStart = utc.Now().Add(-time.Hour)

func reportAt(minute int, commits ...string) *model.Comment {
	r := &model.Report{State: model.ReportReadyForReview}
	for _, sha := range commits {
		r.Commits = append(r.Commits, model.CommitRef{SHA: sha})
	}
	return &model.Comment{ID: bson.NewObjectID(), CreatedAt: reportStart.Add(time.Duration(minute) * time.Minute), Report: r}
}

func verdictAt(minute int, verdict, sha string, report *model.Comment) *model.Comment {
	r := &model.Review{Verdict: verdict, SHA: sha}
	if report != nil {
		r.Report = report.ID
	}
	return &model.Comment{ID: bson.NewObjectID(), CreatedAt: reportStart.Add(time.Duration(minute) * time.Minute), Review: r}
}

// The ok of a report review speaks for its report alone.
func TestOKStands_AReportOKIsForItsReportOnly(t *testing.T) {
	first := reportAt(0)
	ok := verdictAt(1, model.ReviewOK, "", first)
	assert.True(t, model.OKStands([]*model.Comment{first, ok}))

	second := reportAt(2)
	assert.False(t, model.OKStands([]*model.Comment{first, ok, second}), "a newer hand-over is not reviewed")
	late := verdictAt(3, model.ReviewOK, "", first)
	assert.False(t, model.OKStands([]*model.Comment{first, second, late}), "an old reviewer answers after it")
	assert.Equal(t, second, model.ReportToReview([]*model.Comment{first, ok, second}))
	assert.Nil(t, model.ReportToReview([]*model.Comment{first, reportAt(2, "aaaaaaaa")}), "a commit is reviewed as one")
}

func TestOKStands_AReportBackKeepsTheCodeOK(t *testing.T) {
	const sha = "1111111111111111111111111111111111111111"
	code, measured := reportAt(0, sha), reportAt(2)
	ok := verdictAt(1, model.ReviewOK, sha, nil)
	back := verdictAt(3, model.ReviewBack, "", measured)
	all := []*model.Comment{code, ok, measured, back}

	assert.False(t, model.OKStands(all), "the report was sent back")
	assert.True(t, model.OKStandsOn(append(all, verdictAt(4, model.ReviewOK, "", measured)), []string{sha}), "the commit keeps its ok")

	newer := reportAt(5)
	assert.True(t, model.OKStands([]*model.Comment{code, ok, measured, newer, back}), "a back on a replaced report says nothing")
}
