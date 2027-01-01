//go:build integration

package storage_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	releasemodel "iamhero.dev/internal/release/model"
	releasestore "iamhero.dev/internal/release/storage"
)

func (r *handRig) pullsAll(since, until time.Time) []model.Event {
	r.t.Helper()
	events, err := r.events.Between(r.ctx, &orchestrator.EventQuery{ProjectID: r.project, ProjectKey: "DEMO", Since: since, Until: until})
	require.NoError(r.t, err)
	return events
}

// The answer about a tag was lost, but the run that the tag starts came: only how
// that run ended counts.
func TestWake_AFailedTagWhoseRunCame(t *testing.T) {
	for name, c := range map[string]struct {
		run    string
		early  bool // the run was for an earlier tag
		failed bool
		says   []string
	}{
		"the check worked":    {run: "deploy-check", says: []string{}},
		"the deploy worked":   {run: "deploy", says: []string{}},
		"the check failed":    {run: "deploy-check", failed: true, says: []string{"deploy-check a"}},
		"of an earlier tag":   {run: "deploy-check", early: true, says: []string{"release-tag a"}},
		"another check ended": {run: "tests", says: []string{"release-tag a"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			tagAt, runAt := r.now, r.now.Add(10*time.Second)
			if c.early {
				tagAt, runAt = runAt, tagAt
			}
			r.pullsStep(c.run, "a", c.failed, runAt)
			r.pullsStep("release-tag", "a", true, tagAt)
			assert.Equal(t, c.says, r.pullsFailed())
		})
	}
}

// A red check is an event once its log is read, or when the read takes too long.
// A log that comes after that makes no new event.
func TestWake_TheFailingTestsOfARedCheck(t *testing.T) {
	for name, late := range map[string]bool{"in time": false, "the log comes late": true} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			steps := releasestore.NewSteps(r.ses)
			seen := r.now.Add(releasemodel.LogWait)
			st := &releasemodel.Step{TenantID: r.tenant, ProjectID: r.project, SHA: strings.Repeat("a", 40), Name: "main-tests", Failed: true, Conclusion: "failure", Log: releasemodel.LogReading, At: r.now, SeenAt: seen}
			require.NoError(t, steps.Save(r.ctx, st))
			since := r.now.Add(-time.Minute)
			assert.Empty(t, r.pullsAll(since, seen), "it waits for the log")
			next, err := r.events.NextDue(r.ctx, r.project, r.now)
			require.NoError(t, err)
			assert.WithinDuration(t, seen, next, time.Second, "and says when to look again")
			read := r.now.Add(time.Minute)
			if late {
				read = seen.Add(time.Minute)
				events := r.pullsAll(since, read)
				require.Len(t, events, 1)
				assert.Equal(t, releasemodel.LogReading, events[0].Log)
				assert.Empty(t, events[0].Failures)
				since = read
			}
			st.Log, st.Failures = releasemodel.LogRead, []releasemodel.Failure{{Test: "TestCart in acme.example/shop", Error: "cart_test.go:12: got 1"}}
			require.NoError(t, steps.LogRead(r.ctx, st, read))
			events := r.pullsAll(since, read.Add(time.Minute))
			if late {
				assert.Empty(t, events, "it is told once")
				return
			}
			require.Len(t, events, 1)
			assert.Equal(t, st.Failures, events[0].Failures)
			assert.Equal(t, releasemodel.LogRead, events[0].Log)
		})
	}
}

// The log of an older commit takes longer to read than that of a newer one.
func TestWake_TheNewestRedCommitThoughItsLogWasReadFirst(t *testing.T) {
	r := newHand(t)
	r.pullsHeads()
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	for i, sha := range []string{b, a} {
		r.insert("release_steps", &releasemodel.Step{TenantID: r.tenant, ProjectID: r.project, SHA: sha, Name: "tests", Failed: true, Log: releasemodel.LogRead, At: r.now, SeenAt: r.now.Add(time.Duration(i) * time.Second)})
	}
	assert.Equal(t, []string{"tests b"}, r.pullsFailed())
}

// The deploy of a later commit failed and was told. Going back to the earlier one fails
// too: that is new, for all that can run for it again. A check of an earlier commit that ends late is not.
func TestWake_ARollbackFailsAfterAFailedDeploy(t *testing.T) {
	for name, told := range map[string]bool{releasemodel.StepDeploy: true, releasemodel.StepDeployCheck: true, "publish": true, releasemodel.StepMacosRunner: true, "release-build": true, "tests": false} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			r.pullsHeads()
			fails := func(letter string, at time.Time) {
				r.insert("release_steps", &releasemodel.Step{TenantID: r.tenant, ProjectID: r.project, SHA: strings.Repeat(letter, 40), Name: name, Failed: true, Log: releasemodel.LogRead, At: at, SeenAt: at})
			}
			fails("b", r.now)
			events := r.pullsAll(r.now.Add(-time.Minute), r.now.Add(time.Minute))
			require.Len(t, events, 1)
			assert.Equal(t, strings.Repeat("b", 40), events[0].SHA)
			fails("a", r.now.Add(2*time.Minute))
			events = r.pullsAll(r.now.Add(time.Minute), r.now.Add(3*time.Minute))
			if !told {
				assert.Empty(t, events, "a newer commit is red too")
				return
			}
			require.Len(t, events, 1)
			assert.Equal(t, name, events[0].Detail)
			assert.Equal(t, strings.Repeat("a", 40), events[0].SHA)
		})
	}
}
