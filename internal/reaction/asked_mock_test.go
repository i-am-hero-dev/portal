package reaction_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/reaction/mocks"
)

// askedOne is one automatic review, asked of a session, whose attempt has this problem.
func askedOne(task bson.ObjectID, problem string, cancelled bool) []reaction.Record {
	return []reaction.Record{{
		ID: bson.NewObjectID(), TaskID: task, State: reaction.StateRequested,
		Attempts: []reaction.Attempt{{RunID: bson.NewObjectID(), Session: "s-1", Problem: problem, Cancelled: cancelled}},
	}}
}

// Somebody ends an automatic review: its request is given back so that the run is stopped
// and the place freed, unless nobody waited for it. A verdict that is being stored wins.
func TestAsked_End(t *testing.T) {
	for name, tc := range map[string]struct {
		cancelled bool // what Cancel says
		closed    bool // the second read finds the attempt over
		returns   bool
		err       error
	}{
		"waited for":            {cancelled: true, returns: true},
		"its verdict is stored": {err: reaction.ErrVerdictComes},
		"over meanwhile":        {closed: true},
	} {
		t.Run(name, func(t *testing.T) {
			id, records := bson.NewObjectID(), mocks.NewAskedRecords(t)
			rs := askedOne(id, "", false)
			run := rs[0].Attempts[0].RunID
			records.EXPECT().Requests(mock.Anything, id).Return(rs, nil).Once()
			records.EXPECT().Cancel(mock.Anything, rs[0].ID, run, "somebody ended its review").Return(tc.cancelled, nil).Once()
			if !tc.cancelled {
				again := rs
				if tc.closed {
					again = []reaction.Record{rs[0]}
					again[0].State = reaction.StateOK
				}
				records.EXPECT().Requests(mock.Anything, id).Return(again, nil).Once()
			}
			q, err := reaction.Asked{Records: records}.End(t.Context(), id, run.Hex())
			require.ErrorIs(t, err, tc.err)
			assert.Equal(t, tc.returns, q != nil)
		})
	}
	t.Run("no automatic review", func(t *testing.T) {
		id, records := bson.NewObjectID(), mocks.NewAskedRecords(t)
		records.EXPECT().Requests(mock.Anything, id).Return(askedOne(id, "", false), nil).Once()
		q, err := reaction.Asked{Records: records}.End(t.Context(), id, bson.NewObjectID().Hex())
		require.NoError(t, err)
		assert.Nil(t, q)
	})
}

// A verdict that comes after somebody ended the review is told so.
func TestAsked_AcceptAfterTheEnd(t *testing.T) {
	id, records := bson.NewObjectID(), mocks.NewAskedRecords(t)
	rs := askedOne(id, "somebody ended its review", true)
	q := reaction.RequestOf(rs, rs[0].Attempts[0].RunID.Hex())
	q.Cancelled = false // as it was read before the end
	records.EXPECT().Accept(mock.Anything, rs[0].ID, q.ID).Return(false, nil).Once()
	records.EXPECT().Requests(mock.Anything, id).Return(rs, nil).Once()
	late, err := reaction.Asked{Records: records}.Accept(t.Context(), q)
	require.NoError(t, err)
	assert.True(t, late.Cancelled)
	assert.False(t, late.Open)
}
