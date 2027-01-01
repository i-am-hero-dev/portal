package service

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/runner/model"
)

// A request that an older hub decided names nobody: the log as read says who did.
func TestExplain_AnEntryOfAnOlderHub(t *testing.T) {
	r := &model.Run{ApprovalLog: []model.ApprovalRecord{{Handle: "old", Via: model.RefusedUnanswered}}}
	pending := []model.SessionApproval{
		{Handle: "old", Decision: model.Deny},
		{Handle: "new", Decision: model.Deny, Via: model.RefusedUnanswered},
		{Handle: "person", Decision: model.Deny, Via: model.ApprovedOnWeb},
		{Handle: "open"},
	}
	explain(r, pending)
	var told []string
	for _, a := range pending {
		told = append(told, a.Message)
	}
	assert.Equal(t, []string{model.UnansweredMessage, model.UnansweredMessage, "", ""}, told)
}
