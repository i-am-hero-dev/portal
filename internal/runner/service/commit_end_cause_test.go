package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

const waitedForBash = "it waited for a person to allow the tool Bash, and nobody answered"

func commitEnd(t *testing.T) (*CommitReviewEnds, *commitDesk, *endDesk) {
	t.Helper()
	return silentEnds(t)["commit"]()
}

func TestCommitReviewEnds_SaysAndKeepsTheOpenRequest(t *testing.T) {
	s, st, d := commitEnd(t)
	st.run.Reason = "agent turn failed"
	d.events = []model.SessionEvent{asked(1, "a", "Bash", "curl -H secret-token")}
	require.NoError(t, s.RunEnded(t.Context(), "alice", st.run.ID))
	require.Len(t, d.said, 1)
	assert.Contains(t, d.said[0], waitedForBash)
	assert.Equal(t, waitedForBash, st.run.CommitReview.Cause)
	assert.Equal(t, waitedForBash, st.run.Reason)
	assert.NotContains(t, d.said[0], "secret-token")
}

func TestCommitReviewEnds_SaysWhatTheJudgeLeft(t *testing.T) {
	s, st, d := commitEnd(t)
	// The slot holds the hashed id only, never what the judge wrote.
	st.run.Approvals.Left = []string{model.RequestHash("a")}
	d.events = []model.SessionEvent{asked(1, model.RequestHash("a"), "Bash", "curl -H secret-token")}
	require.NoError(t, s.RunEnded(t.Context(), "alice", st.run.ID))
	require.Len(t, d.said, 1)
	const want = "the judge left its request for the tool Bash to a person, and nobody answered"
	assert.Contains(t, d.said[0], want)
	assert.Equal(t, want, st.run.CommitReview.Cause)
	assert.NotContains(t, d.said[0], "secret-token")
}

// The second call reads other events than the first one, which has not commented yet.
func TestCommitReviewEnds_OneCauseAtOnce(t *testing.T) {
	s, st, d := commitEnd(t)
	id := st.run.ID
	d.events = []model.SessionEvent{asked(1, "a", "Bash", "ls")}
	d.first = func() {
		d.events = []model.SessionEvent{asked(2, "b", "Write", "x")}
		require.NoError(t, s.RunEnded(context.Background(), "alice", id))
	}
	require.NoError(t, s.RunEnded(t.Context(), "alice", id))
	require.Len(t, d.said, 1)
	assert.Contains(t, d.said[0], waitedForBash)
	assert.Equal(t, waitedForBash, st.run.CommitReview.Cause)
}

func TestCommitReviewEnds_CauseKeptAcrossRetry(t *testing.T) {
	s, st, d := commitEnd(t)
	d.events = []model.SessionEvent{asked(1, "a", "Bash", "ls")}
	away := errors.New("the database is away")
	st.fail = away
	require.ErrorIs(t, s.RunEnded(t.Context(), "alice", st.run.ID), away)
	d.events = nil // as when the journal has expired meanwhile
	require.NoError(t, s.RunEnded(t.Context(), "alice", st.run.ID))
	require.Len(t, d.said, 1)
	assert.Equal(t, waitedForBash, st.run.CommitReview.Cause)
	assert.Equal(t, 1, st.marked)
	assert.Len(t, d.ended, 1)
}

func TestCommitReviewEnds_LimitAndLostComputer(t *testing.T) {
	for want, set := range map[string]func(*model.Run){
		"its login was at the usage limit": func(r *model.Run) { r.Limit = &model.LimitWait{} },
		"its computer was lost":            func(r *model.Run) { r.KeeperIssue = model.KeeperExpired },
	} {
		s, st, d := commitEnd(t)
		set(st.run)
		require.NoError(t, s.RunEnded(t.Context(), "alice", st.run.ID), want)
		require.Len(t, d.said, 1, want)
		assert.Contains(t, d.said[0], want)
		assert.Equal(t, want, st.run.CommitReview.Cause)
	}
}

// A verdict, end_review and a newer head take the hold of this review off the task.
func TestCommitReviewEnds_NoCauseWithoutTheHold(t *testing.T) {
	s, st, d := commitEnd(t)
	d.task.ReviewHold = nil
	require.NoError(t, s.RunEnded(t.Context(), "alice", st.run.ID))
	assert.Empty(t, d.said)
	assert.Empty(t, st.run.CommitReview.Cause)
	assert.Zero(t, st.marked)
}
