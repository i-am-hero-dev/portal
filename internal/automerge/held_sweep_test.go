package automerge

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/utc"
)

// The sweep still looks at a held pull request whose build is not green: a lost look would
// else leave it unbuilt for good.
func TestSweep_AHeldPullRequestWithoutItsBuild(t *testing.T) {
	w := newSweepWorld(t)
	w.gh.repo.rules.CI = byLabel
	w.hold()
	w.recs.rec.PRs[0].Build = "build"
	w.tick(t)
	assert.Equal(t, []string{sha1}, w.gh.repo.labelled)
	assert.Empty(t, w.gh.repo.merges)

	w.recs.rec.PRs[0].CI = &model.CIResult{Check: "build", Passed: true}
	w.said.list = nil
	w.tick(t)
	assert.Len(t, w.gh.repo.labelled, 1, "a built one is left alone")
}

// A head that no look read the rules for may have a build: a hold does not end the looking.
func TestSweep_AHeldPullRequestNeverLookedAt(t *testing.T) {
	w := newSweepWorld(t)
	w.gh.repo.rules.CI = byLabel
	w.hold()
	w.tick(t)
	assert.Equal(t, []string{sha1}, w.gh.repo.labelled)
	assert.Empty(t, w.gh.repo.merges)
}

// A green result with no look says nothing of the rules: the schedule looks.
func TestSweep_AHeldPullRequestGreenWithoutALook(t *testing.T) {
	w := newSweepWorld(t)
	w.gh.repo.rules.CI = byLabel
	w.hold()
	w.recs.rec.PRs[0].CI = &model.CIResult{Check: "old", Passed: true}
	w.tick(t)
	assert.Equal(t, []string{sha1}, w.gh.repo.labelled)
}

// The check without a label is run again as a job, held or not.
func TestRerun_AJobOnAHeldPullRequest(t *testing.T) {
	w, _ := cutWorld(t)
	w.holdIt()
	w.run(t)
	assert.Len(t, w.recs.rec.Reruns, 1)
	assert.Empty(t, w.gh.repo.merges)
}

// A push to main may change which check is the build: held and green is looked at again.
func TestSweep_APushLooksAtAHeldPullRequest(t *testing.T) {
	w := newSweepWorld(t)
	w.gh.repo.rules.CI = byLabel
	w.hold()
	w.recs.rec.PRs[0].CI = &model.CIResult{Check: "old", Passed: true}
	w.recs.rec.PRs[0].Gate = &model.MergeGate{SHA: sha1, Build: "old", BuildKnown: true, Built: true, At: utc.Now()}
	w.tick(t)
	assert.Zero(t, w.looks, "the schedule leaves it alone")
	w.push(t, "alice/portal")
	assert.Equal(t, []string{sha1}, w.gh.repo.labelled)
	_, open := w.recs.rec.PRs[0].BuildOpen()
	assert.True(t, open, "the old result no longer counts")
	assert.Empty(t, w.gh.repo.merges)
}

// The look after a push was lost: the schedule looks at a held one again after a while.
func TestSweep_AHeldPullRequestWhoseLookIsOld(t *testing.T) {
	w := newSweepWorld(t)
	w.gh.repo.rules.CI = byLabel
	w.hold()
	gate := &model.MergeGate{SHA: sha1, Build: "old", BuildKnown: true, Built: true, At: utc.Now()}
	w.recs.rec.PRs[0].Gate = gate
	w.tick(t)
	assert.Zero(t, w.looks)
	gate.At = gate.At.Add(-2 * heldLookAge)
	w.tick(t)
	assert.Equal(t, []string{sha1}, w.gh.repo.labelled)
}
