package filing_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// A record that fails does not delay the effects of a reopen that succeeded.
func TestFile_ASiblingFailureDelaysNoEffect(t *testing.T) {
	r := newRig(t)
	rd, old := r.again()
	now := r.reopenedBy(rd)
	broken := finding(model.KindDefect, "no-title")
	read := owed(rd, now)
	read.Filings = append(read.Filings, model.Filing{Key: broken.Key, Kind: broken.Kind, State: model.FilingPending})
	r.linkStarts(read)
	r.tasks.EXPECT().FindByFinding(mock.Anything, broken.Key).Return(nil, errors.New("no answer")).Once()
	r.reads(read)
	r.delivers(rd, old.Key, now, nil)

	_, err := r.filer.Link(t.Context(), rd.ID)
	require.NoError(t, err)
}

// A stalled effect ends at its own limit: the others run and the step goes on.
func TestFile_AStalledEffectHoldsNothingElse(t *testing.T) {
	r := newRig(t)
	r.filer.EffectLimit = 10 * time.Millisecond
	rd, old := r.again()
	now := r.reopenedBy(rd)
	r.runsOwed(owed(rd, now, model.EffectParent))
	r.taskIs(now)
	r.notes.EXPECT().CreateWithID(mock.Anything, mock.Anything, now.ID.Hex(), mock.Anything, taskmodel.CommentNote).
		RunAndReturn(func(ctx context.Context, _ bson.ObjectID, _, _, _ string) (*taskmodel.Comment, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}).Once()
	r.audits(rd, old.Key, now)
	r.publishes(rd, old.Key, now)
	r.notifies(rd, old.Key, now)

	_, err := r.filer.Link(t.Context(), rd.ID)
	require.NoError(t, err)
}
