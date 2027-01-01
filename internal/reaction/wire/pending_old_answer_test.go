package wire

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/reaction/wire/mocks"
)

// What an older hub stored has no mark of its record. It is filed with proof that it was
// accepted, or when the record takes it now, and else kept: never dropped.
func TestFilePending_AnAnswerStoredBeforeTheRule(t *testing.T) {
	const filed, kept = true, false
	for name, tc := range map[string]struct {
		late, stale, cancelled, earlier, over, proof, filed bool
		asked, takes                                        bool // the record is asked to take it
	}{
		"proof, replaced since":                {stale: true, proof: true, filed: filed},
		"proof, its run earlier":               {late: true, earlier: true, proof: true, filed: filed},
		"proof, cancelled since":               {cancelled: true, proof: true, filed: filed},
		"late, replaced since":                 {late: true, stale: true, filed: kept},
		"late, cancelled since":                {late: true, cancelled: true},
		"late, its run earlier":                {late: true, earlier: true},
		"not late, replaced":                   {stale: true},
		"not late, still awaited":              {},
		"not late, the run over":               {over: true, asked: true, takes: true, filed: filed},
		"late, the record still current":       {late: true, asked: true, takes: true, filed: filed},
		"late, retired between read and taken": {late: true, asked: true},
	} {
		c, d, marks, said := askedPending(t, reaction.StateRequested, false)
		of := said.Review.UnfiledOf
		of.RecordTakes, of.Late = false, tc.late
		run := reaction.Attempt{RunID: of.Run, Session: "codex-a", Cancelled: tc.cancelled}
		if tc.over {
			run.Problem = "no verdict in time"
		}
		if tc.proof {
			run.AnsweredLate = []bson.ObjectID{said.ID}
		}
		r := &reaction.Record{ID: of.Record, SHA: "c0ffee1", State: reaction.StateRequested, Stale: tc.stale, Attempts: []reaction.Attempt{run}}
		if tc.earlier {
			r.Attempts, r.Earlier = nil, []reaction.Attempt{run}
		}
		records := mocks.NewReviewRecords(t)
		records.EXPECT().Get(mock.Anything, of.Record).Return(r, nil).Once()
		c.Records = records
		if tc.asked {
			takes(c, said, tc.takes, nil)
		}
		if tc.filed {
			marks.EXPECT().SetReviewFiled(mock.Anything, said.ID, "DEMO-2", mock.Anything).Return(nil).Once()
		} // no other mark is written: the work stays on the comment

		require.NoError(t, c.FilePending(t.Context()), name)

		assert.Len(t, d.filed, map[bool]int{true: 1}[tc.filed], name)
	}
}

// Taken, then the filing failed and the commit was replaced: the next sweep files it.
func TestFilePending_ATakenOldAnswerIsFiledAfterAFailure(t *testing.T) {
	c, d, marks, said := askedPending(t, reaction.StateRequested, false)
	of := said.Review.UnfiledOf
	of.RecordTakes, of.Late = false, true
	r := &reaction.Record{ID: of.Record, SHA: "c0ffee1", State: reaction.StateRequested,
		Attempts: []reaction.Attempt{{RunID: of.Run, Session: "codex-a"}}}
	records := mocks.NewReviewRecords(t)
	records.EXPECT().Get(mock.Anything, of.Record).Return(r, nil)
	records.EXPECT().AnswerLate(mock.Anything, of.Record, of.Run, said.ID).RunAndReturn(takeInto(r)).Once()
	c.Records = records
	down := errors.New("lost mark")
	marks.EXPECT().SetReviewFiled(mock.Anything, said.ID, "DEMO-2", mock.Anything).Return(down).Once()
	require.ErrorIs(t, c.filePending(t.Context(), said), down)

	r.Stale = true
	marks.EXPECT().SetReviewFiled(mock.Anything, said.ID, "DEMO-2", mock.Anything).Return(nil).Once()
	require.NoError(t, c.FilePending(t.Context()))
	// Both tries file the one finding of the one comment: the filer makes one task of it, see
	// TestPost_ARetryAfterFilingFindsTheTask.
	require.Len(t, d.filed, 2)
	assert.Equal(t, d.filed[0], d.filed[1])
}

// takeInto writes the taken answer on the record, as the store does.
func takeInto(r *reaction.Record) func(context.Context, bson.ObjectID, bson.ObjectID, bson.ObjectID) (bool, error) {
	return func(_ context.Context, _, _, comment bson.ObjectID) (bool, error) {
		r.Attempts[0].AnsweredLate = append(r.Attempts[0].AnsweredLate, comment)
		return true, nil
	}
}
