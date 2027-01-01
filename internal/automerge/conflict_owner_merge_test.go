package automerge

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// heldForMerge is a pull request with its ok that conflicts while the task waits for the
// owner to merge it.
func heldForMerge(t *testing.T) (*sweepWorld, *endedReviews) {
	t.Helper()
	w, ended := unapprovedWorld(t)
	w.said.add(taskmodel.ReviewOK, sha1, codexSession, actor.TypeAgent)
	tk := w.tasks.task
	tk.Status, tk.HeldFrom = taskmodel.StatusHold, taskmodel.StatusReview
	tk.Questions = []taskmodel.Question{{ID: "Q1", Text: "Merge it?", MergePR: &taskmodel.PullRef{Repo: "Alice/Portal", Number: 7}}}
	return w, ended
}

// The schedule finds it without a push to main, and says it once.
func TestConflictLook_ATaskThatWaitsForTheOwnersMerge(t *testing.T) {
	w, ended := heldForMerge(t)
	w.tick(t)
	w.tick(t)
	assert.Equal(t, sentBackOnce, w.tasks.moves)
	assert.Len(t, w.tasks.comments, 1)
	assert.Equal(t, []string{sha1}, ended.heads)
	assert.Equal(t, model.AutoMergeConflict, w.recs.rec.FindAutoMerge("alice/portal", 7, sha1).Outcome)
	assert.True(t, w.tasks.task.Questions[0].Open(), "the question stays open")
	assert.Empty(t, w.gh.repo.merges)
}

func TestConflictLook_AHeldTaskIsLeftAlone(t *testing.T) {
	for name, change := range map[string]func(tk *taskmodel.Task){
		"held for something else": func(tk *taskmodel.Task) { tk.Questions = nil },
		"another pull request":    func(tk *taskmodel.Task) { tk.Questions[0].MergePR.Number = 8 },
		"held out of progress":    func(tk *taskmodel.Task) { tk.HeldFrom = taskmodel.StatusInProgress },
		"a repair has it": func(tk *taskmodel.Task) {
			id := bson.NewObjectID()
			tk.Repair = &taskmodel.Repair{Started: &id}
		},
	} {
		w, _ := heldForMerge(t)
		change(w.tasks.task)
		w.push(t, "alice/portal")
		_, err := w.act.Run(t.Context(), conflictOnly(w))
		require.NoError(t, err, name)
		assert.Empty(t, w.tasks.moves, name)
		assert.Empty(t, w.tasks.comments, name)
	}
}

func TestConflictLook_TheAnswerCameFirst(t *testing.T) {
	w, _ := heldForMerge(t)
	w.gh.repo.reading = func() { // answered while GitHub is read: the hold ends
		w.tasks.task.Status, w.tasks.task.HeldFrom = taskmodel.StatusInProgress, ""
	}
	_, err := w.act.Run(t.Context(), conflictOnly(w))
	require.NoError(t, err)
	assert.Empty(t, w.tasks.moves)
	assert.Empty(t, w.tasks.comments)
}

// The full gate can see the conflict of an approved head first, and again for a later head
// with the question still open: each move must count as a conflict back.
func TestConflictLook_TheGateMarksTheMove(t *testing.T) {
	for name, change := range map[string]func(tk *taskmodel.Task){
		"held for the merge": func(*taskmodel.Task) {},
		"in review with the question open": func(tk *taskmodel.Task) {
			tk.Status, tk.HeldFrom = taskmodel.StatusReview, ""
		},
	} {
		w, _ := heldForMerge(t)
		change(w.tasks.task)
		_, err := w.act.Run(t.Context(), Input{TenantID: "u1", TaskID: w.tasks.task.ID.Hex(), Repo: "alice/portal", PR: 7, SHA: sha1, Swept: true})
		require.NoError(t, err, name)
		require.Equal(t, sentBackOnce, w.tasks.moves, name)
		last := w.tasks.task.StatusHistory[len(w.tasks.task.StatusHistory)-1]
		assert.True(t, last.ConflictBack, name)
	}
}
