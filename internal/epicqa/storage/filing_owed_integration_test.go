//go:build integration

package storage_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/epicqa/filing/mocks"
	"iamhero.dev/internal/epicqa/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// A record that owes is scanned for until it is delivered; each effect is recorded once.
func TestFiling_ARecordThatOwesWaitsUntilDelivered(t *testing.T) {
	r := newFilerRig(t)
	defect := found(model.KindDefect, "empty-list")
	rd := r.round(model.StateFound, defect)
	require.NoError(t, r.rounds.Marked(r.ctx, rd.ID)) // what a found round owes first is not this
	waits := func() bool {
		rounds, err := r.rounds.Waiting(r.ctx, 100)
		require.NoError(t, err)
		for i := range rounds {
			if rounds[i].ID == rd.ID {
				return true
			}
		}
		return false
	}
	ok, err := r.rounds.Owe(r.ctx, rd.ID, defect.Key, r.child.ID)
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = r.rounds.Settle(r.ctx, rd.ID, defect.Key, &model.Filing{State: model.FilingCancelled, Reason: "replaced"}, utc.Now())
	require.NoError(t, err)
	require.True(t, ok)
	assert.True(t, r.stored(rd.ID).Filings[0].Owed, "a cancel keeps it")
	ok, err = r.rounds.Owe(r.ctx, rd.ID, defect.Key, r.child.ID)
	require.NoError(t, err)
	assert.False(t, ok, "a settled record moves nothing")
	assert.True(t, waits())

	for _, want := range []bool{true, false} {
		ok, err = r.rounds.Ack(r.ctx, rd.ID, defect.Key, model.EffectNotice)
		require.NoError(t, err)
		assert.Equal(t, want, ok)
	}
	for range 2 { // the second changes nothing
		require.NoError(t, r.rounds.Delivered(r.ctx, rd.ID, defect.Key))
	}
	got := r.stored(rd.ID).Filings[0]
	assert.False(t, got.Owed)
	assert.Equal(t, []string{model.EffectNotice}, got.Sent)
	assert.False(t, waits())
}

// The comment keeps failing while the build is replaced: the next round starts, and the
// comment is written once when it can be.
func TestFile_AFailingCommentHoldsNoRoundOfANewerBuild(t *testing.T) {
	r := newFilerRig(t)
	defect := found(model.KindDefect, "empty-list")
	_, err := r.file(r.round(model.StateFound, defect).ID)
	require.NoError(t, err)
	bug := r.defects()[0]
	r.done(bug)
	r.done(r.child)
	rd := r.again(defect)
	notes := r.filer.Comments
	failing := mocks.NewComments(t)
	failing.EXPECT().CreateWithID(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, errors.New("no answer"))
	r.filer.Comments = failing

	_, err = r.file(rd.ID)
	require.NoError(t, err)
	r.move(r.child, taskmodel.StatusReview) // a newer build
	why, err := r.filer.Changed(r.ctx, rd)
	require.NoError(t, err)
	require.NotEmpty(t, why)
	_, err = r.file(rd.ID)
	require.NoError(t, err)

	records, err := r.rounds.Unsettled(r.ctx, r.epic.ID)
	require.NoError(t, err)
	for _, rec := range records {
		assert.NotEqual(t, model.FilingPending, rec.State, "the start gate is open")
	}
	_, err = r.file(r.again(defect).ID)
	require.NoError(t, err)
	assert.Empty(t, r.comments(bug))

	r.filer.Comments = notes
	for range 2 {
		_, err = r.file(rd.ID)
		require.NoError(t, err)
	}
	assert.Len(t, r.comments(bug), 1)
	assert.False(t, r.stored(rd.ID).Filings[0].Owed)
}
