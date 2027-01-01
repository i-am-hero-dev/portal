package reaction_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/reaction/mocks"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/utc"
)

const seatSHA = "a1b2c3d400000000000000000000000000000000"

type seatRig struct {
	task     *taskmodel.Task
	rec      *reaction.Record
	tasks    *mocks.SeatTasks
	said     *taskmocks.CommentStorage
	records  *mocks.SeatRecords
	handoffs *taskmocks.Handoffs
	seats    *reaction.Seats
}

// newSeatRig is a review of seatSHA, asked of nobody yet, on a task that nobody reads.
func newSeatRig(t *testing.T) *seatRig {
	r := &seatRig{
		task: &taskmodel.Task{ID: bson.NewObjectID()}, tasks: mocks.NewSeatTasks(t),
		said: taskmocks.NewCommentStorage(t), records: mocks.NewSeatRecords(t), handoffs: taskmocks.NewHandoffs(t),
	}
	r.rec = &reaction.Record{ID: bson.NewObjectID(), TaskID: r.task.ID, SHA: seatSHA, Review: tasktier.ReviewCheck, State: reaction.StateRequested}
	r.tasks.EXPECT().Get(mock.Anything, r.task.ID).Return(r.task, nil).Maybe()
	r.seats = &reaction.Seats{Tasks: r.tasks, Comments: r.said, Records: r.records, Reviews: r.handoffs}
	return r
}

func (r *seatRig) heldBy(id bson.ObjectID, who string) {
	now := utc.Now()
	r.task.ReviewHold = &taskmodel.ReviewHold{ID: id, Reviewer: who, SHA: seatSHA, StartedAt: now, ExpiresAt: now.Add(time.Hour)}
}

// A task has one place for a reviewer: a review waits while another one has it, its own
// reviewer is not in its way, and one that is over gives it up.
func TestSeats_Free(t *testing.T) {
	own, other := bson.NewObjectID(), bson.NewObjectID()
	for name, tc := range map[string]struct {
		holder  bson.ObjectID
		of      []reaction.Record // the automatic review that has the place
		attempt *reaction.Attempt // the last of the looking record
		ends    bool
		outcome string
		why     string
	}{
		"nobody reads":            {outcome: reaction.Working},
		"its own reviewer":        {holder: own, attempt: &reaction.Attempt{RunID: own}, outcome: reaction.Working},
		"somebody by hand":        {holder: other, outcome: reaction.Later, why: "Opus reads a1b2c3d4 of the task"},
		"another automatic one":   {holder: other, of: []reaction.Record{{Attempts: []reaction.Attempt{{RunID: other}}, State: reaction.StateRequested}}, outcome: reaction.Later, why: "Opus reads"},
		"a replaced one, at work": {holder: other, of: []reaction.Record{{SHA: seatSHA, Stale: true, State: reaction.StateRequested, Attempts: []reaction.Attempt{{RunID: other}}}}, outcome: reaction.Later, why: "is being stopped"},
		"a replaced one, stopped": {holder: other, of: []reaction.Record{{Stale: true, State: reaction.StateRequested, Attempts: []reaction.Attempt{{RunID: other, Problem: "replaced"}}}}, ends: true, outcome: reaction.Working},
		"its own ended attempt": {
			holder: own, attempt: &reaction.Attempt{RunID: own, Problem: "ended"},
			of: []reaction.Record{{Attempts: []reaction.Attempt{{RunID: own, Problem: "ended"}}}}, ends: true, outcome: reaction.Working,
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newSeatRig(t)
			if tc.attempt != nil {
				r.rec.Attempts = []reaction.Attempt{*tc.attempt}
			}
			if !tc.holder.IsZero() {
				r.heldBy(tc.holder, "Opus")
			}
			r.said.EXPECT().FindByTaskID(mock.Anything, r.task.ID).Return(nil, nil).Maybe()
			r.records.EXPECT().ByTask(mock.Anything, r.task.ID).Return(tc.of, nil).Maybe()
			if tc.ends {
				r.handoffs.EXPECT().EndReview(mock.Anything, r.task.ID.Hex(), tc.holder.Hex()).Return(task.ErrReviewNotCurrent).Once()
			}
			step, err := r.seats.Free(t.Context(), r.rec)
			require.NoError(t, err)
			assert.Equal(t, tc.outcome, step.Outcome)
			assert.Contains(t, step.Why, tc.why)
		})
	}
}

// The attempt takes the place under its own id; a review that was first makes it wait.
func TestSeats_Sit(t *testing.T) {
	for name, refused := range map[string]error{
		"free": nil, "another was first": task.ErrReviewInProgress, "it has its verdict": task.ErrAlreadyReviewed, "a verdict came between": task.ErrHandoffChanged,
	} {
		t.Run(name, func(t *testing.T) {
			r := newSeatRig(t)
			a := &reaction.Attempt{RunID: bson.NewObjectID(), Model: "claude-opus-5-6", Session: "s-1"}
			r.handoffs.EXPECT().StartReview(mock.Anything, r.task.ID.Hex(), mock.MatchedBy(func(in *task.ReviewStartInput) bool {
				return in.ID == a.RunID && in.SHA == seatSHA && in.SessionID == "s-1" && in.Model == a.Model
			})).Return(&taskmodel.ReviewHold{}, refused).Once()
			step, err := r.seats.Sit(t.Context(), r.rec, a)
			require.NoError(t, err)
			assert.Equal(t, refused != nil, step.Outcome == reaction.Later)
		})
	}
}

// Nobody reads while a review waits for the budget, so it leaves the place to others.
func TestReviewer_AWaitingReviewHoldsNoPlace(t *testing.T) {
	r := newSeatRig(t)
	records, runs := mocks.NewRecords(t), mocks.NewRuns(t)
	a := reaction.Attempt{RunID: bson.NewObjectID(), Model: "claude-sonnet-5-6"}
	r.rec.Attempts = []reaction.Attempt{a}
	records.EXPECT().Get(mock.Anything, r.rec.ID).Return(r.rec, nil)
	r.said.EXPECT().FindByTaskID(mock.Anything, r.task.ID).Return(nil, nil)
	r.handoffs.EXPECT().StartReview(mock.Anything, r.task.ID.Hex(), mock.Anything).Return(&taskmodel.ReviewHold{}, nil).Once()
	runs.EXPECT().Start(mock.Anything, r.rec, mock.Anything).Return(&reaction.NotNow{Why: "the reviews of the day are used up"}).Once()
	r.handoffs.EXPECT().EndReview(mock.Anything, r.task.ID.Hex(), a.RunID.Hex()).Return(nil).Once()

	step, err := (&reaction.Reviewer{Records: records, Runs: runs, Seats: r.seats}).Begin(t.Context(), r.rec.ID, 0)
	require.NoError(t, err)
	assert.Equal(t, reaction.Later, step.Outcome)
	assert.Equal(t, "the reviews of the day are used up", step.Why)
}
