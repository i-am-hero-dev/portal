package filing_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/filing"
	"iamhero.dev/internal/epicqa/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// S1: two defects become subtasks, the gap one owner question, the idea a someday task
// without a parent, and the noise nothing.
func TestFile_EachKindGoesToItsPlace(t *testing.T) {
	r := newRig(t)
	defects := []model.Finding{finding(model.KindDefect, "empty-list"), finding(model.KindDefect, "no-sort")}
	gap, idea := finding(model.KindGap, "who-edits"), finding(model.KindBeyond, "export")
	rd := r.round(model.StateFound, defects[0], defects[1], gap, idea, finding(model.KindNoise, "slow"))
	require.Len(t, rd.Filings, 4, "none for the noise")
	all := []string{defects[0].Key, defects[1].Key, gap.Key, idea.Key}

	r.linkStarts(rd)
	r.absent(defects[0].Key, defects[1].Key, idea.Key)
	r.reads(rd)
	r.reads(rd)
	r.unchanged(r.child)
	r.writes(rd, defects...)
	r.epicIs(r.epic)
	var q *taskmodel.Question
	asked := r.tasks.EXPECT().AddGapQuestion(mock.Anything, r.epic.ID, 0, filing.Question(rd, &gap, 1, r.now)).
		Run(func(_ context.Context, _ bson.ObjectID, _ int, sent *taskmodel.Question) { q = sent }).Return(true, nil).Once()
	r.settles(rd, gap.Key, r.toQuestion("Q1")).NotBefore(asked)
	made := r.subtask(idea.Key, taskmodel.StatusSomeday, 0)
	r.settles(rd, idea.Key, toTask(made)).NotBefore(r.creates(r.ideaInput(rd, &idea), made))
	r.reads(moved(rd, all...))

	step, err := r.file(rd.ID)
	require.NoError(t, err)
	assert.Zero(t, step.Pending)
	assert.Contains(t, r.defectInput(rd, &defects[0]).Description, "GET /prices 200, 0 rows")
	require.NotNil(t, q)
	assert.Equal(t, gap.Key, q.Gap)
	assert.Equal(t, "May a member edit a price?", q.Text)
	assert.Equal(t, "No, only the owner.", q.Recommended)
	assert.Contains(t, q.Why, "the list was empty")
}

// S2: a passed round files its ideas and stays passed.
func TestFile_APassedRoundFilesItsIdeas(t *testing.T) {
	r := newRig(t)
	idea := finding(model.KindBeyond, "export")
	rd := r.round(model.StatePassed, idea)
	r.linkStarts(rd)
	r.absent(idea.Key)
	r.reads(rd)
	r.reads(rd)
	r.unchanged(r.child)
	made := r.subtask(idea.Key, taskmodel.StatusSomeday, 0)
	r.creates(r.ideaInput(rd, &idea), made) // no parent: no new subtask
	r.settles(rd, idea.Key, toTask(made))
	r.reads(moved(rd, idea.Key))

	_, err := r.file(rd.ID)
	require.NoError(t, err)
	assert.Equal(t, model.StatePassed, rd.State)
}

// S7: a stale and a not_run round have no records, and asking files nothing.
func TestFile_NothingForARoundThatDoesNotCount(t *testing.T) {
	for _, state := range []string{model.StateStale, model.StateNotRun} {
		r := newRig(t)
		rd := r.round(state, finding(model.KindDefect, "empty-list-"+state))
		assert.Empty(t, rd.Filings, state)
		r.linkStarts(rd)
		r.reads(rd)
		step, err := r.file(rd.ID)
		require.NoError(t, err)
		assert.Zero(t, step.Pending)
	}
}
