package tierlabel_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSync_TheLabelsFollowTheTier(t *testing.T) {
	w := newWorld(t, 7)
	w.labels[7] = []string{"by alice", "ci"}
	for _, step := range []struct {
		tier []string
		want []string
	}{
		{nil, []string{"by alice", "ci", "tier:unknown"}},
		{[]string{"fix"}, []string{"by alice", "ci", "tier:fix"}},
		{[]string{"runtime"}, []string{"by alice", "ci", "tier:runtime"}},
		{[]string{"infra", "contract"}, []string{"by alice", "ci", "tier:infra", "tier:contract"}},
	} {
		w.actual(step.tier...)
		require.NoError(t, w.act.Sync(context.Background(), w.in))
		assert.ElementsMatch(t, step.want, w.labels[7])
	}
}

func TestSync_TwiceWritesOnce(t *testing.T) {
	w := newWorld(t, 7)
	w.actual("infra", "contract")
	require.NoError(t, w.act.Sync(context.Background(), w.in))
	require.NoError(t, w.act.Sync(context.Background(), w.in))
	assert.Equal(t, []string{"tier:infra", "tier:contract"}, w.labels[7])
	assert.Equal(t, 2, w.writes)
}

// A prediction stored after the diff was read asks for a look too, and does not win.
func TestSync_ALateTriggerReadsTheTaskAsItIsNow(t *testing.T) {
	w := newWorld(t, 7)
	w.actual("runtime")
	require.NoError(t, w.act.Sync(context.Background(), w.in))
	w.task.Tier.Predicted = "fix"
	require.NoError(t, w.act.Sync(context.Background(), w.in))
	assert.Equal(t, []string{"tier:runtime"}, w.labels[7])
}

func TestSync_AMissingLabelIsCreatedWithItsColour(t *testing.T) {
	w := newWorld(t, 7)
	require.NoError(t, w.act.Sync(context.Background(), w.in))
	require.NoError(t, w.act.Sync(context.Background(), w.in))
	assert.Equal(t, []string{"tier:unknown cccccc"}, w.made)
}

func TestSync_ARetryFinishesAPartialChange(t *testing.T) {
	w := newWorld(t, 7)
	w.labels[7] = []string{"tier:fix"}
	w.actual("runtime")
	w.fail["remove tier:fix"] = errors.New("no answer")
	require.Error(t, w.act.Sync(context.Background(), w.in))
	require.NoError(t, w.act.Sync(context.Background(), w.in))
	assert.Equal(t, []string{"tier:runtime"}, w.labels[7])
}

func TestSync_OneFailingPullRequestDoesNotStopTheOthers(t *testing.T) {
	w := newWorld(t, 7, 8)
	w.actual("fix")
	w.fail["add tier:fix"] = errors.New("no answer")
	require.ErrorContains(t, w.act.Sync(context.Background(), w.in), "PR #7")
	assert.Equal(t, []string{"tier:fix"}, w.labels[8])
}

func TestSync_AClosedPullRequestIsLeftAlone(t *testing.T) {
	w := newWorld(t, 7)
	w.closed[7] = true
	w.actual("fix")
	require.NoError(t, w.act.Sync(context.Background(), w.in))
	assert.Zero(t, w.writes)
}
