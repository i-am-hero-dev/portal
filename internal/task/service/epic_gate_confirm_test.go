package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// shownFinding is what the rig's gate reports while it blocks.
var shownFinding = []taskmodel.QABlocker{{Round: 2, Key: "lost-answer"}}

func TestEpicGate_OnlyAPersonConfirms(t *testing.T) {
	system := actor.Set(testCtx(), actor.Actor{ID: "auto-merge", Type: actor.TypeSystem, Name: "auto-merge"})
	for name, ctx := range map[string]context.Context{"an agent": agentCtx(), "the system": system} {
		t.Run(name, func(t *testing.T) {
			r := newEpicRig(t, blocks)
			err := r.close(ctx, task.UpdateInput{QAConfirm: shownFinding, Checkoff: true})
			var found *task.QAFindingsError
			require.ErrorAs(t, err, &found)
			assert.Equal(t, taskmodel.StatusReview, r.status(r.epic))
		})
	}
}

func TestEpicGate_APersonsConfirmation(t *testing.T) {
	other := []taskmodel.QABlocker{{Round: 3, Key: "lost-answer"}}
	for name, tc := range map[string]struct {
		second gateAnswer
		shown  []taskmodel.QABlocker
		status string
	}{
		"what was shown":            {blocks, shownFinding, taskmodel.StatusDone},
		"fewer block than shown":    {free, shownFinding, taskmodel.StatusDone},
		"the same key, other round": {blocks, other, taskmodel.StatusReview},
		"the second look fails":     {gateAnswer{err: errors.New("no answer")}, shownFinding, taskmodel.StatusInProgress},
	} {
		t.Run(name, func(t *testing.T) {
			r := newEpicRig(t, blocks, tc.second)
			if tc.status == taskmodel.StatusReview {
				r.answers = []gateAnswer{blocks}
			}
			err := r.close(testCtx(), task.UpdateInput{QAConfirm: tc.shown})
			assert.Equal(t, tc.status, r.status(r.epic))
			if tc.status == taskmodel.StatusDone {
				require.NoError(t, err)
				assert.Equal(t, 1, completions(r))
				return
			}
			require.Error(t, err)
			assert.Zero(t, completions(r))
		})
	}
}
