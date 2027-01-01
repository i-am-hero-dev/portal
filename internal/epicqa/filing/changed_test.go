package filing_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/epicqa/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func twelve() []model.Finding {
	out := make([]model.Finding, 12)
	for i := range out {
		out[i] = finding(model.KindDefect, fmt.Sprintf("defect-%02d", i+1))
	}
	return out
}

// firstBatch expects the link step of twelve defects and the batch of the first ten.
func (r *rig) firstBatch(rd *model.Round) []*taskmodel.Task {
	r.linkStarts(rd)
	r.absent(keys(rd.Findings)...)
	r.reads(rd)
	r.reads(rd)
	r.unchanged(r.child)
	made := r.writes(rd, rd.Findings[:10]...)
	r.reads(moved(rd, keys(rd.Findings[:10])...))
	return made
}

// After the first batch of ten the epic changes: the ten stay filed, the other two are
// cancelled and nothing more is written: the mocks expect no Create then.
func TestFile_TheEpicChangedBeforeABatch(t *testing.T) {
	for name, change := range map[string]func(r *rig, own []*taskmodel.Task) string{
		"a newer commit": func(r *rig, own []*taskmodel.Task) string {
			subs := append([]*taskmodel.Task{r.child}, own...)
			r.reading(r.epic, subs...)
			r.merges(r.newerCommit(), subs...)
			return "a newer commit of the epic, " + newer + ", landed after the round, which is about " + sha
		},
		"an own subtask moved and back": func(r *rig, own []*taskmodel.Task) string {
			own[0].StatusHistory = make([]taskmodel.StatusChange, 2) // in progress, and todo again
			r.reading(r.epic, append([]*taskmodel.Task{r.child}, own...)...)
			return "the subtask " + own[0].Key + " that the filing wrote was moved"
		},
		"an own subtask cancelled": func(r *rig, own []*taskmodel.Task) string {
			own[0].Status, own[0].StatusHistory = taskmodel.StatusCancelled, make([]taskmodel.StatusChange, 1)
			r.reading(r.epic, append([]*taskmodel.Task{r.child}, own...)...)
			return "the subtask " + own[0].Key + " that the filing wrote was moved"
		},
		"a subtask of the contract cancelled": func(r *rig, own []*taskmodel.Task) string {
			gone := *r.child
			gone.Status, gone.StatusHistory = taskmodel.StatusCancelled, make([]taskmodel.StatusChange, 2)
			r.reading(r.epic, append([]*taskmodel.Task{&gone}, own...)...)
			return "the subtask DEMO-2 of the round was cancelled"
		},
		"the epic cancelled": func(r *rig, own []*taskmodel.Task) string {
			epic := *r.epic
			epic.Status = taskmodel.StatusCancelled
			r.reading(&epic, append([]*taskmodel.Task{r.child}, own...)...)
			return "the epic is cancelled"
		},
		"a new subtask of somebody else": func(r *rig, own []*taskmodel.Task) string {
			foreign := r.subtask("", taskmodel.StatusTodo, 0)
			r.reading(r.epic, append([]*taskmodel.Task{r.child, foreign}, own...)...)
			return "a new subtask " + foreign.Key + " was added after the round"
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			rd := r.round(model.StateFound, twelve()...)
			own := r.firstBatch(rd)
			step, err := r.filer.Link(t.Context(), rd.ID)
			require.NoError(t, err)
			require.Equal(t, 12, step.Pending)
			step, err = r.filer.Write(t.Context(), rd.ID)
			require.NoError(t, err)
			require.Equal(t, 2, step.Pending, "ten are filed")

			r.reads(moved(rd, keys(rd.Findings[:10])...))
			why := change(r, own)
			r.epicIs(r.epic)
			r.absent(keys(rd.Findings[10:])...)
			r.settles(rd, rd.Findings[10].Key, cancelled(why))
			r.settles(rd, rd.Findings[11].Key, cancelled(why))
			r.reads(moved(rd, keys(rd.Findings)...))
			step, err = r.filer.Write(t.Context(), rd.ID)
			require.NoError(t, err)
			assert.Equal(t, why, step.Changed)
			assert.Zero(t, step.Pending)
		})
	}
}

// S11: the filing's own subtasks are no change, also after a stop between a write and its
// record.
func TestFile_TheFilingsOwnSubtasksAreNoChange(t *testing.T) {
	t.Run("in one go", func(t *testing.T) {
		r := newRig(t)
		rd := r.round(model.StateFound, twelve()...)
		own := r.firstBatch(rd)
		r.reads(moved(rd, keys(rd.Findings[:10])...))
		r.unchanged(append([]*taskmodel.Task{r.child}, own...)...)
		r.writes(rd, rd.Findings[10:]...)
		r.reads(moved(rd, keys(rd.Findings)...))

		step, err := r.file(rd.ID)
		require.NoError(t, err)
		assert.Zero(t, step.Pending)
		assert.Empty(t, step.Changed)
	})
	t.Run("after a stop", testOwnSubtasksAfterAStop)
}
