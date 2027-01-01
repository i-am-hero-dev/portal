package automerge

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery/model"
)

// holdIt puts the pull request of the world on hold, as a person who merges it would.
func (w *world) holdIt() {
	w.recs.rec.PRs = []model.PR{{Repo: "alice/portal", Number: 7, State: model.PROpen, HeadSHA: sha1, Holds: []model.PRHold{{Reason: "a person merges it"}}}}
}

func TestStartCI_AHeldPullRequestIsBuilt(t *testing.T) {
	w := labelWorld(t)
	w.holdIt()
	assert.Equal(t, ActionWait, w.run(t).Action)
	assert.Equal(t, []string{sha1}, w.gh.repo.labelled)

	w.gh.repo.checks = append(w.gh.repo.checks, labelRun(ciCheck("build", "success")))
	res := w.run(t)
	assert.Equal(t, ActionBlock, res.Action)
	assert.Equal(t, "on hold: a person merges it", res.Reason)
	assert.Empty(t, w.gh.repo.merges)
}

func TestStartCI_AHoldAtTheLastRead(t *testing.T) {
	w := labelWorld(t)
	w.lastRead(w.holdIt)
	w.run(t)
	assert.Equal(t, []string{sha1}, w.gh.repo.labelled)
	assert.Empty(t, w.gh.repo.merges)
}

func TestStartCI_AHeldPullRequestIsToldThatNoRunCame(t *testing.T) {
	w := labelWorld(t)
	w.holdIt()
	now := w.clock()
	w.run(t)
	*now = now.Add(model.CIAskAgain - 1)
	assert.Equal(t, ActionBlock, w.run(t).Action)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "has not started")
}

// The hold came after the look had read the record.
func TestRerun_OnAHeldPullRequest(t *testing.T) {
	w, _ := cutCIWorld(t)
	w.gh.repo.unlabelling = w.holdIt
	assert.Equal(t, ActionWait, w.run(t).Action)
	assert.Equal(t, []string{sha1}, w.gh.repo.labelled)
	assert.Len(t, w.recs.rec.Reruns, 1)
}
