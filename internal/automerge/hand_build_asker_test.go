package automerge

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// asKey marks the waiting entry as asked for by a key of the project manager.
func (w *world) asKey(t *testing.T) {
	t.Helper()
	w.askBuild(t)
	w.recs.rec.Builds[0].Asker = "pm"
}

func TestBuild_HistoryNamesTheKey(t *testing.T) {
	w := redBuild(t)
	w.asKey(t)
	w.run(t)
	w.onlyRun(2, "completed", "success")
	w.run(t)

	history := strings.Join(w.tasks.comments, "\n")
	assert.Contains(t, history, "the project manager (pm) asked to build commit")
	assert.Contains(t, history, "had ended failure")
	require.Len(t, w.runLines(), 1)
	assert.Contains(t, w.runLines()[0], "Asked by the project manager (pm)")
}

// The key cannot open the task page, so a refusal is a line of the history.
func TestBuild_RefusalIsSaidToTheKey(t *testing.T) {
	w := redBuild(t)
	w.asKey(t)
	w.recs.rec.Builds[0].SHA = "0000000"
	w.run(t)

	assert.Contains(t, strings.Join(w.tasks.comments, "\n"), "Not started: the pull request got a new commit.")
}
