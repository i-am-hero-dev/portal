package automerge

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery/model"
)

func TestBuild_RunsCannotBeRead(t *testing.T) {
	w := redBuild(t)
	w.askBuild(t)
	w.run(t)
	w.addCheck(2, "build", "completed", "success", "")
	w.gh.repo.runsErr = errors.New("502")

	res := w.run(t)

	assert.Equal(t, ActionWait, res.Action)
	assert.Empty(t, w.tasks.moves, "the old red sends nothing back")
}

func TestBuild_NoRunComes(t *testing.T) {
	w := redBuild(t)
	now := w.clock()
	w.askBuild(t)
	w.run(t)
	*now = now.Add(model.CIStartGrace + time.Second)

	w.run(t)

	assert.Equal(t, model.BuildRefused, w.built().State, "the attempt is given back")
}

func TestBuild_AnOldWishIsNotStarted(t *testing.T) {
	w := redBuild(t)
	now := w.clock()
	w.askBuild(t)
	*now = now.Add(model.BuildAskedFor)

	w.run(t)

	w.nothingStarted(t, "old wish")
	require.NoError(t, model.CanBuild(w.recs.rec.Builds, *now), "it can be asked for again")
}

func TestBuild_NotBesideIamherosOwnRun(t *testing.T) {
	w := redBuild(t)
	w.askBuild(t)
	w.recs.rec.Reruns = []model.Rerun{{Repo: "alice/portal", Number: 7, SHA: sha1, Check: "build", Workflow: 1, Run: 1, At: w.act.now()}}

	w.run(t)

	assert.Empty(t, w.gh.repo.labelled)
	assert.Equal(t, model.BuildRefused, w.built().State)
}

func TestBuild_DoesNotUseUpTheSecondRun(t *testing.T) {
	w := redBuild(t)
	w.askBuild(t)
	w.run(t)
	w.addCheck(2, "build", "completed", "failure", limitLog)

	res := w.run(t)

	assert.Equal(t, ActionWait, res.Action, res.Reason)
	require.Len(t, w.recs.rec.Reruns, 1, res.Reason)
}

func TestBuild_TheHistorySaysWhoAndWhy(t *testing.T) {
	w := redBuild(t)
	w.askBuild(t)
	w.run(t)

	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "the owner asked")
	assert.Contains(t, w.tasks.comments[0], "had ended failure")
}
