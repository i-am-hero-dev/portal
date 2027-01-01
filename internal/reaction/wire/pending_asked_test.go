package wire

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/reaction/wire/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// askedPending is a sweep over one stored answer of an asked review whose follow-ups are
// not filed; its record is as given.
func askedPending(t *testing.T, state string, stale bool) (*Checks, *checkDesk, *mocks.ReviewMarks, *taskmodel.Comment) {
	t.Helper()
	run, record := bson.NewObjectID(), bson.NewObjectID()
	points := []taskmodel.ReviewPoint{{Severity: taskmodel.SeverityShould, What: "a rare order"}}
	said := &taskmodel.Comment{ID: bson.NewObjectID(), TenantID: "alice", TaskID: bson.NewObjectID(), Review: &taskmodel.Review{
		Verdict: taskmodel.ReviewOK, Summary: "read it", FollowUps: points, Unfiled: points,
		UnfiledOf: &taskmodel.ReviewRun{Record: record, Run: run, RecordTakes: true},
	}}
	d := &checkDesk{said: []*taskmodel.Comment{said}}
	records := mocks.NewReviewRecords(t)
	records.EXPECT().Get(mock.Anything, record).Return(&reaction.Record{ID: record, SHA: "c0ffee1", State: state, Stale: stale,
		Attempts: []reaction.Attempt{{RunID: run, Session: "codex-a"}}}, nil).Maybe()
	marks := mocks.NewReviewMarks(t)
	marks.EXPECT().Unfiled(mock.Anything).Return(d.said, nil).Once()
	return &Checks{Marks: marks, Records: records, Tasks: d, FollowUps: d, Log: zap.NewNop()}, d, marks, said
}

func TestFilePending_ASettledAskedReview(t *testing.T) {
	c, d, marks, said := askedPending(t, reaction.StateOK, false)
	var body string
	marks.EXPECT().SetReviewFiled(mock.Anything, said.ID, "DEMO-2", mock.Anything).
		Run(func(_ context.Context, _ bson.ObjectID, _, b string) { body = b }).Return(nil).Once()
	require.NoError(t, c.FilePending(t.Context()))
	assert.Len(t, d.filed, 1)
	assert.Contains(t, body, "Follow-ups in DEMO-2")
}

func TestFilePending_AReplacedReviewFilesNothing(t *testing.T) {
	c, d, marks, said := askedPending(t, reaction.StateRequested, true)
	takes(c, said, false, nil)
	marks.EXPECT().SetReviewFollowUpTask(mock.Anything, said.ID, "").Return(nil).Once()
	require.NoError(t, c.FilePending(t.Context()))
	assert.Empty(t, d.filed)
}

// The run ran out of time between the accept and the settling: the record has to take the
// answer, also one that was stored as not late.
func TestFilePending_ARunThatIsOverFilesOnlyWhatTheRecordTakes(t *testing.T) {
	for name, taken := range map[string]bool{"taken": true, "replaced meanwhile": false} {
		c, d, marks, said := askedPending(t, reaction.StateRequested, false)
		overRun(t, c, said)
		takes(c, said, taken, nil)
		if taken {
			marks.EXPECT().SetReviewFiled(mock.Anything, said.ID, "DEMO-2", mock.Anything).Return(nil).Once()
		} else {
			marks.EXPECT().SetReviewFollowUpTask(mock.Anything, said.ID, "").Return(nil).Once()
		}
		require.NoError(t, c.FilePending(t.Context()), name)
		assert.Len(t, d.filed, map[bool]int{true: 1}[taken], name)
	}
}

// A verdict that settled its record files, also when it was stored as late.
func TestFilePending_ASettledLateAnswerNeedsNoTaking(t *testing.T) {
	c, d, marks, said := askedPending(t, reaction.StateBack, true)
	said.Review.UnfiledOf.Late = true
	marks.EXPECT().SetReviewFiled(mock.Anything, said.ID, "DEMO-2", mock.Anything).Return(nil).Once()
	require.NoError(t, c.FilePending(t.Context()))
	assert.Len(t, d.filed, 1)
}

// overRun makes the record of said one whose only run gave no verdict in time.
func overRun(t *testing.T, c *Checks, said *taskmodel.Comment) {
	t.Helper()
	of, records := said.Review.UnfiledOf, mocks.NewReviewRecords(t)
	records.EXPECT().Get(mock.Anything, of.Record).Return(&reaction.Record{ID: of.Record, SHA: "c0ffee1", State: reaction.StateRequested,
		Attempts: []reaction.Attempt{{RunID: of.Run, Session: "codex-a", Problem: "no verdict in time"}}}, nil).Once()
	c.Records = records
}

func TestFilePending_AReviewNotSettledYetWaits(t *testing.T) {
	c, d, _, _ := askedPending(t, reaction.StateRequested, false) // no mark is expected
	require.NoError(t, c.FilePending(t.Context()))
	assert.Empty(t, d.filed)
}

// An answer that came after its record stopped waiting and that the record took before a
// newer commit came is filed whatever came after.
func TestFilePending_ALateAnswerIsFiledWhateverCameAfter(t *testing.T) {
	c, d, marks, said := askedPending(t, reaction.StateRequested, true)
	lateAnswer(c, said, true, nil)
	marks.EXPECT().SetReviewFiled(mock.Anything, said.ID, "DEMO-2", mock.Anything).Return(nil).Once()
	require.NoError(t, c.FilePending(t.Context()))
	assert.Len(t, d.filed, 1)
}

// A newer commit came before the hub settled the answer: the sweep files nothing either.
func TestFilePending_AReplacedLateAnswerFilesNothing(t *testing.T) {
	c, d, marks, said := askedPending(t, reaction.StateRequested, true)
	lateAnswer(c, said, false, nil)
	marks.EXPECT().SetReviewFollowUpTask(mock.Anything, said.ID, "").Return(nil).Once()
	require.NoError(t, c.FilePending(t.Context()))
	assert.Empty(t, d.filed)

	down := errors.New("no database")
	c, d, _, said = askedPending(t, reaction.StateRequested, true)
	lateAnswer(c, said, false, down)
	require.ErrorIs(t, c.FilePending(t.Context()), down)
	assert.Empty(t, d.filed)
}

// lateAnswer marks said as a late answer and says what the record answers to it.
func lateAnswer(c *Checks, said *taskmodel.Comment, taken bool, err error) {
	said.Review.UnfiledOf.Late = true
	takes(c, said, taken, err)
}

// takes says what the record answers when it is asked to take the answer of said.
func takes(c *Checks, said *taskmodel.Comment, taken bool, err error) {
	of := said.Review.UnfiledOf
	c.Records.(*mocks.ReviewRecords).EXPECT().AnswerLate(mock.Anything, of.Record, of.Run, said.ID).Return(taken, err).Once()
}

func TestFilePending_ARecordThatCannotBeRead(t *testing.T) {
	down := errors.New("no database")
	for name, tc := range map[string]struct {
		read    error
		dropped bool
	}{"it is gone": {reaction.ErrNotFound, true}, "the read fails": {down, false}} {
		c, d, marks, said := askedPending(t, reaction.StateOK, false)
		records := mocks.NewReviewRecords(t)
		records.EXPECT().Get(mock.Anything, said.Review.UnfiledOf.Record).Return(nil, tc.read).Once()
		c.Records = records
		if tc.dropped {
			marks.EXPECT().SetReviewFollowUpTask(mock.Anything, said.ID, "").Return(nil).Once()
			require.NoError(t, c.FilePending(t.Context()), name)
		} else {
			require.ErrorIs(t, c.FilePending(t.Context()), down, name)
		}
		assert.Empty(t, d.filed, name)
	}
}

func TestFilePending_MixedAskedRetry(t *testing.T) {
	for _, moved := range []bool{true, false} {
		c, d, marks, said := askedPending(t, reaction.StateOK, false)
		rv := said.Review
		work := taskmodel.ReviewPoint{Severity: "should", Likelihood: "sometimes", What: "new"}
		rv.FollowUps = []taskmodel.ReviewPoint{{Severity: "nit", What: "typo"}, {Severity: "should", What: "old", Destination: "DEMO-3", CoveredBy: "DEMO-3"}}
		if moved {
			rv.Verdict = "back"
			rv.Points = []taskmodel.ReviewPoint{work}
		} else {
			rv.FollowUps = append(rv.FollowUps, work)
		}
		require.NoError(t, rv.Normalize())
		rv.Unfiled = rv.ToFile(0)
		marks.EXPECT().SetReviewFiled(mock.Anything, said.ID, "DEMO-2", mock.Anything).Return(errors.New("lost mark")).Once()
		require.Error(t, c.filePending(t.Context(), said))
		marks.EXPECT().SetReviewFiled(mock.Anything, said.ID, "DEMO-2", mock.MatchedBy(func(body string) bool { return strings.Contains(body, "typo") && strings.Contains(body, "DEMO-3") })).Return(nil).Once()
		require.NoError(t, c.FilePending(t.Context()))
		require.Len(t, d.filed, 2)
		for _, p := range d.filed {
			require.Equal(t, "new", p.What)
		}
	}
}
