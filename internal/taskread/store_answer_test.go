package taskread_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/taskread"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/errx"
)

func ready(tier string) *taskread.Answer {
	return &taskread.Answer{Outcome: model.ReadingReady, Goal: "g", Fit: "f", Size: "s", Done: "d", States: []string{}, Races: []string{"two starts"}, Tests: []string{}, OutOfScope: []string{}, Tier: tier}
}

// reading puts a running reading on the task and returns its id.
func (r *rig) reading() bson.ObjectID {
	r.task.Reading = r.read("")
	return r.task.Reading.ID
}

// saves expects the answer to be kept: the task comes back with it.
func (r *rig) saves() {
	r.readings.EXPECT().SaveAnswer(mock.Anything, r.task.ID, r.task.Reading.ID, "codex-reader", mock.Anything).
		RunAndReturn(func(_ context.Context, _, _ bson.ObjectID, _ string, a *model.ReadingAnswer) (*model.Task, error) {
			if r.task.Reading.Answer == nil && r.task.Reading.Outcome == "" {
				r.task.Reading.Answer = a
			}
			return r.task, nil
		}).Once()
}

// writes expects the comment of the reading, which is found again by the id of the reading.
func (r *rig) writes(err error) {
	r.comments.EXPECT().CreateWithID(mock.Anything, r.task.Reading.ID, r.task.ID.Hex(), mock.MatchedBy(func(body string) bool {
		return strings.HasPrefix(body, "## Spec review: ready\n") && strings.Contains(body, "**Tests**\n- none")
	}), model.CommentProgress).Return(nil, err).Once()
}

func (r *rig) publishes() {
	r.readings.EXPECT().PublishAnswer(mock.Anything, r.task.ID, r.task.Reading.ID).Return(nil).Once()
}

// The comment is written first, then the tier, and only then the outcome, which lets the
// task go. A comment that failed leaves the task held, and the answer is sent again.
func TestAnswer_CommentThenTierThenOutcome(t *testing.T) {
	r := newRig(t)
	id := r.reading()
	r.task.Tier = predicted("runtime", false)
	ctx := t.Context()
	var order []string
	r.saves()
	r.writes(errors.New("the database is away"))
	_, _, err := r.svc.Answer(ctx, r.task, id, "codex-reader", ready("fix"))
	require.ErrorContains(t, err, "send it again")
	assert.Empty(t, r.task.Reading.Outcome)

	// Sent again, also with another tier: what was saved first is finished.
	r.saves()
	r.writes(task.ErrCommentExists)
	r.tasks.EXPECT().GetByID(mock.Anything, r.task.ID.Hex()).Return(r.task, nil).Once()
	r.tiers.EXPECT().RecordReadTier(mock.Anything, r.task, r.task.Reading.Answer.Gen, "fix", mock.MatchedBy(func(why string) bool { return strings.Contains(why, id.Hex()) })).
		Run(func(context.Context, *model.Task, string, string, string) { order = append(order, "tier") }).Return(true, nil).Once()
	r.readings.EXPECT().PublishAnswer(mock.Anything, r.task.ID, id).Run(func(context.Context, bson.ObjectID, bson.ObjectID) { order = append(order, "outcome") }).Return(nil).Once()
	stale, note, err := r.svc.Answer(ctx, r.task, id, "codex-reader", ready("no-such-tier"))
	require.NoError(t, err)
	assert.False(t, stale)
	assert.Equal(t, "the predicted tier is fix now", note)
	assert.Equal(t, []string{"tier", "outcome"}, order)
}

// Once the outcome counts a repeat writes nothing.
func TestAnswer_ARepeatChangesNothing(t *testing.T) {
	r := newRig(t)
	id := r.reading()
	r.task.Reading.Outcome = model.ReadingReady
	r.saves()
	_, note, err := r.svc.Answer(t.Context(), r.task, id, "codex-reader", ready("fix"))
	require.NoError(t, err)
	assert.Empty(t, note)
}

// Nothing is stored for an answer that is not whole, names no tier of the set, or comes from
// a reading that was replaced.
func TestAnswer_Refused(t *testing.T) {
	r := newRig(t)
	id := r.reading()
	lacking := ready("")
	lacking.Tests = nil
	_, _, err := r.svc.Answer(t.Context(), r.task, id, "codex-reader", lacking)
	require.ErrorContains(t, err, "tests is required")
	_, _, err = r.svc.Answer(t.Context(), r.task, id, "codex-reader", ready("huge"))
	require.ErrorContains(t, err, `tier "huge" is not in the set in force: fix, runtime`)

	r.readings.EXPECT().SaveAnswer(mock.Anything, r.task.ID, id, "codex-reader", mock.Anything).Return(nil, task.ErrReadingNotYours).Once()
	_, _, err = r.svc.Answer(t.Context(), r.task, id, "codex-reader", ready(""))
	require.ErrorIs(t, err, task.ErrReadingNotYours)
}

// The answer is about the text that was read: after an edit it lets nothing pass and its
// tier is not written.
func TestAnswer_AnOlderText(t *testing.T) {
	r := newRig(t)
	id := r.reading()
	r.task.Description = "another scope"
	r.saves()
	r.writes(nil)
	r.tasks.EXPECT().GetByID(mock.Anything, r.task.ID.Hex()).Return(r.task, nil).Once()
	r.publishes()
	stale, note, err := r.svc.Answer(t.Context(), r.task, id, "codex-reader", ready("fix"))
	require.NoError(t, err)
	assert.True(t, stale)
	assert.Contains(t, note, "the text changed since")
}

// What keeps a corrected tier from being written; the answer counts all the same.
func TestAnswer_TheTierStays(t *testing.T) {
	for name, c := range map[string]struct {
		set    func(r *rig)
		record func(r *rig)
		want   string
	}{
		"the owner set one": {func(r *rig) { r.task.Tier = &tasktier.Values{Owner: "runtime"} }, nil, "the owner set the tier runtime, so it stays"},
		"it is that one":    {func(r *rig) { r.task.Tier = predicted("fix", false) }, nil, ""},
		"the write fails": {nil, func(r *rig) {
			r.tiers.EXPECT().RecordReadTier(mock.Anything, r.task, mock.Anything, "fix", mock.Anything).Return(false, errx.Conflict("no tiers here")).Once()
		}, "the tier was not corrected: no tiers here"},
		"somebody writes the task all the time": {nil, func(r *rig) {
			r.tiers.EXPECT().RecordReadTier(mock.Anything, r.task, mock.Anything, "fix", mock.Anything).Return(false, nil).Times(3)
		}, "somebody changed the task at the same moment"},
		"the text changes right before the write": {nil, func(r *rig) {
			r.tiers.EXPECT().RecordReadTier(mock.Anything, r.task, mock.Anything, "fix", mock.Anything).
				Run(func(context.Context, *model.Task, string, string, string) {
					r.task.Description = "changed at that moment"
				}).Return(false, nil).Once()
		}, "the text changed since"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			id := r.reading()
			if c.set != nil {
				c.set(r)
			}
			r.tasks.EXPECT().GetByID(mock.Anything, r.task.ID.Hex()).Return(r.task, nil)
			if c.record != nil {
				c.record(r)
			}
			r.saves()
			r.writes(nil)
			r.publishes()
			_, note, err := r.svc.Answer(t.Context(), r.task, id, "codex-reader", ready("fix"))
			require.NoError(t, err)
			assert.Contains(t, note, c.want)
			if c.want == "" {
				assert.Empty(t, note)
			}
		})
	}
}
