package automerge

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/prpolicy"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
)

// A push comes after the look read the pull request: its commit has no ok.
func TestStartCI_APushJustBeforeTheLabel(t *testing.T) {
	w := labelWorld(t)
	w.act.Reviews = &pushingReviews{then: func() { w.gh.repo.pr.HeadSHA = sha2 }}
	assert.Equal(t, ActionWait, w.run(t).Action)
	assert.Empty(t, w.gh.repo.labelled)
	assert.Nil(t, w.recs.rec.CIAskOf("alice/portal", 7))
}

// pushingReviews says ok, and then runs while the look goes on.
type pushingReviews struct {
	fakeReviews
	then func()
}

func (p *pushingReviews) MergeHold(context.Context, *taskmodel.Task, string, string, bool) (reaction.Hold, error) {
	p.then()
	return reaction.Hold{}, nil
}

func TestStartCI_ARefusalIsSaidOnce(t *testing.T) {
	w := labelWorld(t)
	w.reserves("+a", "-a")
	for range 2 {
		w.gh.repo.labelDown = fmt.Errorf("%w: 403", ErrLabelRefused)
		assert.Equal(t, ActionBlock, w.run(t).Action)
	}
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "its checks cannot be started")
	w.run(t)
	assert.Equal(t, []string{sha1}, w.gh.repo.labelled, "the permission was given meanwhile")
}

func TestStartCI_AskedAgainMuchLater(t *testing.T) {
	w := labelWorld(t)
	w.reserves("+a", "+b", "-b", "-b")
	now := w.clock()
	w.run(t)
	*now = now.Add(model.CIAskAgain - time.Second)
	assert.Equal(t, ActionBlock, w.run(t).Action)
	assert.Len(t, w.gh.repo.labelled, 1)
	*now = now.Add(time.Second)
	assert.Equal(t, ActionWait, w.run(t).Action)
	assert.Len(t, w.gh.repo.labelled, 2)

	// The run ended, but its check has another name: it does not start over and over.
	w.gh.repo.checks = append(w.gh.repo.checks, ciCheck("build (linux)", "success"))
	for range 3 {
		*now = now.Add(model.CIAskAgain)
		assert.Equal(t, ActionFail, w.run(t).Action)
	}
	assert.Len(t, w.gh.repo.labelled, 2)
	assert.Empty(t, w.gh.repo.merges)
}

func TestStartCI_AFileThatCannotBeUsed(t *testing.T) {
	w := labelWorld(t)
	w.gh.repo.rules, w.gh.repo.rulesErr = prpolicy.Policy{}, &prpolicy.CIError{Why: errors.New("line 1")}
	for _, checks := range [][]Check{nil, w.gh.repo.checks} {
		w.gh.repo.checks = checks
		res := w.run(t)
		assert.Equal(t, ActionBlock, res.Action)
		assert.Contains(t, res.Reason, prpolicy.CIPath)
	}
	assert.Empty(t, w.gh.repo.merges)
	assert.Empty(t, w.gh.repo.labelled)
}

// lastRead runs do at the last read of the pull request before the label: the look reads
// it once, and startCI twice.
func (w *world) lastRead(do func()) {
	r := w.gh.repo
	r.reading = func() { r.reading = func() { r.reading = do } }
}

func TestStartCI_AChangeAtTheLastRead(t *testing.T) {
	for name, change := range map[string]func(*world){
		"a push":            func(w *world) { w.gh.repo.pr.HeadSHA = sha2 },
		"a draft":           func(w *world) { w.gh.repo.pr.Draft = true },
		"a conflict":        func(w *world) { w.gh.repo.pr.MergeableState = "dirty" },
		"another check red": func(w *world) { w.gh.repo.checks = []Check{ciCheck("verify-commits", "failure")} },
	} {
		w := labelWorld(t)
		w.lastRead(func() { change(w) })
		w.run(t)
		assert.NotNil(t, w.recs.rec.CIAskOf("alice/portal", 7), "%s: it came after the first reads", name)
		assert.Empty(t, w.gh.repo.labelled, name)
	}
}

// What changed since the look read it is seen before the old label is taken off too.
func TestStartCI_AChangeBeforeTheOldLabelGoes(t *testing.T) {
	for name, check := range map[string]Check{
		"red": ciCheck("verify-commits", "failure"), "pending": {Name: "verify-commits", Status: "in_progress", AppID: GitHubActionsAppID},
	} {
		w := labelWorld(t)
		w.gh.repo.pr.Labels = []string{"ci"}
		w.act.Reviews = &pushingReviews{then: func() { w.gh.repo.checks = []Check{check} }}
		assert.Equal(t, Result{Action: ActionWait, Reason: ciLookWait}, w.run(t), name)
		assert.Equal(t, []string{"ci"}, w.gh.repo.pr.Labels, name)
		assert.Empty(t, w.gh.repo.labelled, name)
	}
}

func TestStartCI_ABackJustBeforeTheLabel(t *testing.T) {
	w := labelWorld(t)
	rv := &movingReviews{}
	w.act.Reviews = rv
	w.lastRead(func() { rv.version, rv.hold = "2", reaction.Hold{Why: "said back", Settled: true} })
	assert.Equal(t, Result{Action: ActionWait, Reason: verdictWait}, w.run(t))
	assert.Equal(t, ActionBlock, w.run(t).Action)
	assert.Empty(t, w.gh.repo.labelled)
}

// movingReviews are reviews whose version the test changes.
type movingReviews struct {
	fakeReviews
	version string
}

func (m *movingReviews) Version(context.Context, bson.ObjectID) (string, error) {
	return m.version, nil
}

func TestStartCI_TheSecondLabelFails(t *testing.T) {
	w := labelWorld(t)
	w.reserves("+a", "-a", "-a")
	now := w.clock()
	w.run(t)
	*now = now.Add(model.CIAskAgain)
	w.gh.repo.labelDown = errors.New("502")
	assert.Equal(t, labelWait, w.run(t).Reason)
	assert.Empty(t, w.gh.repo.pr.Labels, "the first one is off already")
	w.run(t)
	assert.Len(t, w.gh.repo.labelled, 2)
	for range 3 {
		*now = now.Add(model.CIAskAgain)
		assert.Equal(t, ActionFail, w.run(t).Action)
	}
	assert.Len(t, w.gh.repo.labelled, 2)
}

func TestStartCI_TakenOffByHand(t *testing.T) {
	w := labelWorld(t)
	w.reserves("+a", "-a", "-a")
	now := w.clock()
	for range 4 {
		w.run(t)
		w.gh.repo.pr.Labels = nil
		*now = now.Add(model.CIStartGrace)
	}
	assert.Equal(t, ActionFail, w.run(t).Action)
	assert.Len(t, w.gh.repo.labelled, 2)
}
