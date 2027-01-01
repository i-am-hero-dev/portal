package refresh_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func onMain(key, letter string, deploys ...deliverymodel.Deploy) deliverymodel.Delivery {
	d := recordOf(key)
	d.Commits, d.Deploys = []deliverymodel.Commit{{Repo: "acme/app", SHA: sha(letter), OnDefault: true}}, deploys
	return d
}

func statusOf(t *testing.T, r records, commit string) *release.CommitStatus {
	t.Helper()
	got, err := newSite(t, r).svc.Status(alice(), project, commit)
	require.NoError(t, err)
	return got
}

// told is the step that the service saves of a check run, nil when it keeps nothing.
func told(t *testing.T, r records, name, letter, conclusion string, when time.Time) *model.Step {
	t.Helper()
	saved := finished(t, newSite(t, r), name, letter, conclusion, when)
	if len(saved) == 0 {
		return nil
	}
	return &saved[0]
}

func TestStatus_WhereACommitIsAndHowItsStepsEnded(t *testing.T) {
	r, gh := released()
	gh.add("a", "feat: export (DEMO-1)")
	gh.add("b", "feat: import (DEMO-2)")
	r.line = read(t, r, gh)
	r.line.Heads = []string{sha("a"), sha("b")}

	now := utc.Now()
	tests := told(t, r, "tests", "a", "success", now)
	require.NotNil(t, tests)
	assert.Nil(t, told(t, r, "tests", "b", "cancelled", now), "says nothing")
	require.NotNil(t, told(t, r, "tests", "b", "failure", now))
	assert.Nil(t, told(t, r, model.LibraryCheck, "a", "failure", now), "about a library, not this commit")
	assert.Nil(t, told(t, r, "tests", "c", "failure", now), "a commit of another branch")
	build := told(t, r, "release-build "+sha("a"), "b", "success", now) // ran at the head, built a
	require.NotNil(t, build)
	deploy := told(t, r, "deploy "+sha("a"), "b", "failure", now)
	require.NotNil(t, deploy)
	assert.Equal(t, []any{sha("a"), "release-build"}, []any{build.SHA, build.Name})
	// Told late, or of an older commit: the storage keeps the newest run of a step.
	late := told(t, r, "deploy "+sha("a"), "b", "success", now.Add(-time.Minute))
	require.NotNil(t, late)
	assert.Equal(t, now.Add(-time.Minute), late.At)
	older := told(t, r, "deploy "+sha("d"), "b", "success", now.Add(-2*time.Hour))
	require.NotNil(t, older)
	assert.Equal(t, sha("d"), older.SHA)

	r.delivery = []deliverymodel.Delivery{onMain("DEMO-1", "a")}
	r.stepsAt, r.deploy = []model.Step{*tests, *build, *deploy}, deploy
	got := statusOf(t, r, sha("a")[:8])
	assert.Equal(t, model.WhereWaiting, got.Where)
	assert.Equal(t, []string{"DEMO-1"}, got.Tasks)
	names := map[string]bool{}
	for i := range got.Steps {
		names[got.Steps[i].Name] = !got.Steps[i].Failed
		assert.Contains(t, got.Steps[i].URL, "https://github.com/")
	}
	assert.Equal(t, map[string]bool{"tests": true, "release-build": true, "deploy": false}, names)
	assert.True(t, newSite(t, r).state().Deploy.Failed)
	r.delivery, r.stepsAt = nil, nil
	_, err := newSite(t, r).svc.Status(alice(), project, sha("c"))
	require.Error(t, err)

	// b ships, with a in it.
	gh.built = map[string][]string{sha("a"): {sha("0")}, sha("b"): {sha("a"), sha("0")}}
	live := deliverymodel.Deploy{Env: deliverymodel.EnvProduction, SHA: sha("b"), At: now.Add(time.Hour)}
	newSite(t, r).deploys("acme/app", "b")
	r.line.Production = sha("b")
	r.delivery = []deliverymodel.Delivery{onMain("DEMO-1", "a", live)}
	assert.Equal(t, model.WhereUnknown, statusOf(t, r, sha("a")).Where, "the branch is not read since")
	gh.branch.Commits, gh.branch.Total, gh.pushed = nil, 0, nil
	r.line = read(t, r, gh)
	both := []deliverymodel.Delivery{onMain("DEMO-1", "a", live), onMain("DEMO-2", "b", live)}
	r.delivery, r.deployed = both[1:], both
	got = statusOf(t, r, "")
	assert.Equal(t, []any{sha("b"), model.WhereProduction, []string{"DEMO-1", "DEMO-2"}}, []any{got.SHA, got.Where, got.Released})
	r.delivery, r.deployed = both[:1], nil
	assert.Equal(t, model.WhereReleased, statusOf(t, r, sha("a")).Where)

	// A rollback puts a on production again.
	newSite(t, r).deploys("acme/app", "a")
	r.line.Production = sha("a")
	gh.add("b", "feat: import (DEMO-2)")
	gh.branch.Commits[0].Parents = []string{sha("a")}
	r.line = read(t, r, gh)
	got = statusOf(t, r, "")
	assert.Equal(t, []string{sha("a"), model.WhereProduction}, []string{got.SHA, got.Where}, "the version that was brought back")
	assert.Equal(t, model.WhereWaiting, statusOf(t, r, sha("b")).Where, "no longer live")

	// Another tenant with the same repo sees none of it: it has no line.
	bob := newSite(t, records{})
	_, err = bob.svc.Status(tenant.Set(alice(), "bob"), project, "")
	require.ErrorIs(t, err, release.ErrNotFound)
	bob.lines.AssertCalled(t, "Get", mock.Anything, project)
}

// Main was P, then A; a force push made it P, then B. A was never on production,
// neither now nor after B went live.
func TestStatus_ACommitThatWasForcedOffTheBranch(t *testing.T) {
	r, gh := released()
	gh.built = map[string][]string{sha("b"): {sha("0")}}
	// where is asked with a task that remembers the commit, as for one that was pushed.
	where := func(letter string) string {
		r.delivery = []deliverymodel.Delivery{onMain("DEMO-1", letter)}
		return statusOf(t, r, sha(letter)).Where
	}
	gh.add("a", "feat: export (DEMO-1)")
	r.line = read(t, r, gh)
	assert.Equal(t, model.WhereWaiting, where("a"))
	gh.branch.Commits = nil
	gh.add("b", "feat: import (DEMO-2)")
	r.delivery = nil
	r.line = read(t, r, gh)
	assert.Equal(t, []string{model.WhereUnknown, model.WhereWaiting, model.WhereProduction}, []string{where("a"), where("b"), where("0")})
	newSite(t, r).deploys("acme/app", "b")
	r.line.Production = sha("b")
	gh.branch.Commits, gh.branch.Total = nil, 0
	r.delivery = nil
	r.line = read(t, r, gh)
	assert.Equal(t, []string{model.WhereUnknown, model.WhereProduction, model.WhereReleased}, []string{where("a"), where("b"), where("0")})
}
