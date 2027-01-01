package model_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

func TestParseApprovalRules(t *testing.T) {
	got, err := model.ParseApprovalRules("  Allow  Bash(git status*)\r\n\ndeny Write\n")
	require.NoError(t, err)
	require.Equal(t, []string{"allow Bash(git status*)", "deny Write"}, got)
	for _, bad := range []string{"Bash", "allow", "ask Bash", "allow Bash(ls", "allow Bash ls)", "allow (ls)", "allow " + strings.Repeat("x", 300), strings.Repeat("allow Read\n", 51)} {
		_, err = model.ParseApprovalRules(bad)
		require.Error(t, err, bad)
	}
}

func TestPendingApprovalsBelongToTheCurrentLease(t *testing.T) {
	r := model.Run{SessionID: "s", LeaseEpoch: 2, Approvals: model.ApprovalSlot{Epoch: 1, Session: "s", Pending: []model.SessionApproval{{Handle: "h"}}}}
	require.Empty(t, r.PendingApprovals())
	r.Approvals.Epoch = 2
	require.Len(t, r.PendingApprovals(), 1)
}

func TestUnanswered(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	started := model.Orchestration{Slot: "executor-1"}
	late, soon := now.Add(-model.AnswerTime), now.Add(-model.AnswerTime+time.Second)
	for name, tc := range map[string]struct {
		run   model.Orchestration
		epoch int64
		ask   model.SessionApproval
		want  int
	}{
		"nobody answered":             {started, 1, model.SessionApproval{Since: late}, 1},
		"a person still has a second": {started, 1, model.SessionApproval{Since: soon}, 0},
		"already answered":            {started, 1, model.SessionApproval{Since: late, Decision: model.Allow}, 0},
		"time not known":              {started, 1, model.SessionApproval{}, 0},
		"request of an old lease":     {started, 2, model.SessionApproval{Since: late}, 0},
		"a person's own run":          {model.Orchestration{}, 1, model.SessionApproval{Since: late}, 0},
		"the orchestrator itself":     {model.Orchestration{Slot: "orchestrator-1", Orchestrator: &model.OrchestratorJob{}}, 1, model.SessionApproval{Since: late}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			r := model.Run{SessionID: "s", LeaseEpoch: tc.epoch, Orchestration: tc.run, Approvals: model.ApprovalSlot{Epoch: 1, Session: "s", Pending: []model.SessionApproval{tc.ask}}}
			require.Len(t, r.Unanswered(now), tc.want)
		})
	}
}

// A review, a reading and an answer to a decision have no slot, and nobody sits beside them.
func TestUnanswered_AReview(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	late, soon := now.Add(-model.AnswerTime), now.Add(-model.AnswerTime+time.Second)
	r := model.Run{SessionID: "s", LeaseEpoch: 1, CommitReview: &model.CommitReview{}, Approvals: model.ApprovalSlot{Epoch: 1, Session: "s",
		Pending: []model.SessionApproval{{Handle: "a", Since: late}, {Handle: "b", Since: soon}}}}

	got := r.Unanswered(now)
	require.Len(t, got, 1, "each request has its own time")
	require.Equal(t, "a", got[0].Handle)
	require.Equal(t, model.UnansweredReviewMessage, r.UnansweredText())

	r.LeaseEpoch = 2
	require.Empty(t, r.Unanswered(now), "a request of an earlier lease")
}

func TestRulesWith_AReviewGetsNoMore(t *testing.T) {
	r := model.Run{CommitReview: &model.CommitReview{}}
	require.Equal(t, []string{"deny Write"}, r.RulesWith([]string{"deny Write"}))
}
