package model_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/task/model"
)

func TestReport_NoCodeHasNoCommits(t *testing.T) {
	for _, state := range []string{model.ReportWorking, model.ReportBlocked, model.ReportReadyForReview} {
		r := &model.Report{State: state, Summary: "nothing to do", NoCode: true, Commits: []model.CommitRef{{SHA: "aaaaaaa1"}}}
		assert.ErrorContains(t, r.Normalize(), "no_code", state)
	}
}
