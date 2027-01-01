package automerge

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/tenant"
)

// runHook runs a hook and takes it away, so that what it does can come here again.
func runHook(hook *func()) {
	if then := *hook; then != nil {
		*hook = nil
		then()
	}
}

func (r *fakeRepo) Label(_ context.Context, _ int, label string) error {
	if err := r.labelDown; err != nil {
		r.labelDown = nil
		return err
	}
	if !slices.Contains(r.pr.Labels, label) {
		r.pr.Labels, r.puts = append(slices.Clone(r.pr.Labels), label), append(r.puts, label)
		if label != criticalLabel {
			r.labelled = append(r.labelled, r.pr.HeadSHA)
		}
	}
	runHook(&r.labelling)
	err := r.labelFail
	r.labelFail = nil
	return err
}

func (r *fakeRepo) Unlabel(_ context.Context, _ int, label string) error {
	runHook(&r.unlabelling)
	if r.unlabelErr != nil {
		return r.unlabelErr
	}
	r.pr.Labels = slices.DeleteFunc(slices.Clone(r.pr.Labels), func(l string) bool { return l == label })
	return nil
}

// clock is the time of the activity, for a test to move.
func (w *world) clock() *time.Time {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	w.act.Now = func() time.Time { return now }
	return &now
}

func (w *world) tryDrop() error {
	return w.act.DropCILabel(tenant.Set(context.Background(), "u1"), w.tasks.task.ID, "alice/portal", 7)
}

func TestStartCI_TwoLooksAtOnce(t *testing.T) {
	w := labelWorld(t)
	w.gh.repo.pr.Labels = []string{"ci"} // of an earlier head: both looks have seen it
	w.gh.repo.unlabelling = func() {
		assert.Equal(t, Result{Action: ActionWait, Reason: ciLookWait}, w.run(t))
		assert.Empty(t, w.gh.repo.labelled)
	}
	w.run(t)
	w.run(t)
	assert.Equal(t, []string{sha1}, w.gh.repo.labelled)
}

func TestDropCILabel_WhileTheChecksAreStarted(t *testing.T) {
	w := labelWorld(t)
	w.gh.repo.pr.Labels = []string{"ci"}
	w.gh.repo.unlabelling = func() { require.ErrorContains(t, w.tryDrop(), "being started") }
	w.run(t)
	require.NoError(t, w.tryDrop(), "the next try")
	assert.Equal(t, []string{"ci"}, w.gh.repo.pr.Labels)
	assert.Equal(t, []string{sha1}, w.gh.repo.labelled)
}

func TestStartCI_WhileTheLabelIsTakenOff(t *testing.T) {
	w := labelWorld(t)
	w.run(t)
	w.push(sha2)
	w.gh.repo.unlabelling = func() {
		assert.Equal(t, ciLookWait, w.run(t).Reason)
		assert.Len(t, w.gh.repo.labelled, 1, "not while it is taken off")
	}
	w.drop(t)
	assert.Empty(t, w.gh.repo.pr.Labels)
	w.run(t)
	assert.Equal(t, []string{sha1, sha2}, w.gh.repo.labelled)
}

func TestStartCI_TheLeaseOfADeadLook(t *testing.T) {
	w := labelWorld(t)
	now := w.clock()
	w.recs.rec.LockCI("alice/portal", 7, bson.NewObjectID(), *now, now.Add(ciLease))
	*now = now.Add(ciLease - time.Millisecond)
	assert.Equal(t, ciLookWait, w.run(t).Reason)
	assert.Empty(t, w.gh.repo.labelled)
	*now = now.Add(time.Millisecond)
	w.run(t)
	assert.Equal(t, []string{sha1}, w.gh.repo.labelled)
}

func TestDropCILabel_GitHubIsBehind(t *testing.T) {
	w := labelWorld(t)
	w.run(t)
	w.recs.rec.PRs = []model.PR{{Repo: "alice/portal", Number: 7, State: model.PROpen, HeadSHA: sha2}}
	require.Error(t, w.tryDrop(), "GitHub still shows the commit that the label was put on for")
	w.push(sha2)
	require.NoError(t, w.tryDrop())
	assert.Empty(t, w.gh.repo.pr.Labels)
}

func TestDropCILabel_FailureAndRefusal(t *testing.T) {
	w := labelWorld(t)
	w.gh.repo.pr.Labels = []string{"ci"}
	w.gh.repo.unlabelErr = errors.New("502")
	require.Error(t, w.tryDrop())
	w.gh.repo.unlabelErr = ErrLabelRefused
	require.NoError(t, w.tryDrop(), "no use in another try")
	w.gh.repo.unlabelErr, w.gh.openErr = nil, ErrNoAccess
	require.NoError(t, w.tryDrop(), "nor here")
	w.gh.openErr = nil
	require.NoError(t, w.tryDrop(), "the lease was given back each time")
	assert.Empty(t, w.gh.repo.pr.Labels)
}
