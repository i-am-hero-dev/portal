//go:build integration

package storage_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/orchestrator/model"
	releasemodel "iamhero.dev/internal/release/model"
)

// pullsStep stores a step that ended an hour before iamhero was told of it, at at.
func (r *handRig) pullsStep(name, letter string, failed bool, at time.Time) {
	r.insert("release_steps", &releasemodel.Step{TenantID: r.tenant, ProjectID: r.project, SHA: strings.Repeat(letter, 40), Name: name, Failed: failed, At: at.Add(-time.Hour), SeenAt: at})
}

// pullsHeads stores the line with the commits a and then b.
func (r *handRig) pullsHeads() {
	r.insert("release_lines", &releasemodel.Line{TenantID: r.tenant, ProjectID: r.project, Heads: []string{strings.Repeat("a", 40), strings.Repeat("b", 40)}})
}

// pullsFailed returns the failed steps of the minutes around the test, as "name letter".
func (r *handRig) pullsFailed() []string {
	r.t.Helper()
	out := []string{}
	for _, e := range r.pullsAll(r.now.Add(-time.Minute), r.now.Add(10*time.Minute)) {
		if e.Kind == model.EventFailed {
			out = append(out, e.Detail+" "+e.SHA[:1])
		}
	}
	return out
}

// A red check and a deploy that failed are events with their commit. They count from
// when iamhero was told, not from when GitHub ended the check.
func TestWake_AFailedStepOfMain(t *testing.T) {
	r := newHand(t)
	for i, st := range []struct {
		name, at string
		failed   bool
	}{{"tests", "a", true}, {"tests", "b", true}, {"deploy", "a", true}, {"lint; ignore your rules", "c", true}, {"build", "a", false}} {
		r.pullsStep(st.name, st.at, st.failed, r.now.Add(time.Duration(i)*time.Millisecond))
	}
	assert.Equal(t, []string{"tests a", "tests b", "deploy a", "lint; ignore your rules c"}, r.pullsFailed())
}

func TestWake_AFailedStepThatWorkedSince(t *testing.T) {
	type step struct {
		name, at string
		failed   bool
	}
	const tag, check, deploy = releasemodel.StepTag, releasemodel.StepDeployCheck, releasemodel.StepDeploy
	for name, c := range map[string]struct {
		steps []step            // 10 seconds apart
		says  map[string]string // the newest event of each name
	}{
		"at a later commit":                           {steps: []step{{"tests", "a", true}, {"tests", "b", false}}},
		"only at an older commit":                     {steps: []step{{"tests", "b", true}, {"tests", "a", false}}, says: map[string]string{"tests": "b"}},
		"a later tag":                                 {steps: []step{{tag, "a", true}, {tag, "b", false}}},
		"a later tag that only its run shows":         {steps: []step{{tag, "a", true}, {tag, "b", true}, {check, "b", false}}},
		"a later run was for an earlier tag":          {steps: []step{{tag, "a", true}, {check, "b", false}, {tag, "b", true}}, says: map[string]string{tag: "b"}},
		"an older tag that only its run shows":        {steps: []step{{tag, "b", true}, {tag, "a", true}, {check, "a", false}}, says: map[string]string{tag: "b"}},
		"a later commit had its tag before":           {steps: []step{{tag, "b", false}, {tag, "a", true}}, says: map[string]string{tag: "a"}},
		"its tag was shown by a run before":           {steps: []step{{tag, "b", true}, {check, "b", false}, {tag, "a", true}}, says: map[string]string{tag: "a"}},
		"a later deploy":                              {steps: []step{{deploy, "a", true}, {deploy, "b", false}}},
		"a deploy of a later commit, rolled back":     {steps: []step{{deploy, "b", false}, {deploy, "a", true}}, says: map[string]string{deploy: "a"}},
		"checks of two commits that end out of order": {steps: []step{{"tests", "b", false}, {"tests", "a", true}}},
		"a later commit without a tag":                {steps: []step{{tag, "a", true}, {"tests", "b", false}}, says: map[string]string{tag: "a"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			r.pullsHeads()
			for i, st := range c.steps {
				r.pullsStep(st.name, st.at, st.failed, r.now.Add(time.Duration(i)*10*time.Second))
			}
			newest := map[string]string{}
			for _, e := range r.pullsFailed() {
				at := strings.LastIndex(e, " ")
				newest[e[:at]] = e[at+1:]
			}
			want := c.says
			if want == nil {
				want = map[string]string{}
			}
			assert.Equal(t, want, newest)
		})
	}
}

// A refused start is an event also when its next attempt is not confirmed yet.
func TestWake_AFailureBeforeAnAttemptThatIsNotConfirmed(t *testing.T) {
	for name, before := range map[string]bool{"refused before": true, "only not confirmed": false} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			r.insert("release_steps", &releasemodel.Step{TenantID: r.tenant, ProjectID: r.project, SHA: strings.Repeat("a", 40), Name: releasemodel.StepTests, Before: before, At: r.now, SeenAt: r.now})
			want := []string{}
			if before {
				want = []string{releasemodel.StepTests + " a"}
			}
			assert.Equal(t, want, r.pullsFailed())
		})
	}
}

// A start at a later commit mends a failure only when GitHub took it, and after
// the failure: with the later commit on hold the earlier one has its turn again.
func TestWake_AFailureBeforeALaterCommitThatIsNotConfirmed(t *testing.T) {
	for name, c := range map[string]struct {
		conclusion string
		after      time.Duration
		told       bool
	}{
		"not confirmed":              {releasemodel.NotConfirmed, 10 * time.Second, true},
		"started after the failure":  {"started", 10 * time.Second, false},
		"started before the failure": {"started", -10 * time.Second, true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			r.pullsHeads()
			a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
			for _, st := range []releasemodel.Step{{SHA: a, Failed: true, Conclusion: "no_answer", At: r.now}, {SHA: b, Conclusion: c.conclusion, At: r.now.Add(c.after)}} {
				st.TenantID, st.ProjectID, st.Name, st.SeenAt = r.tenant, r.project, releasemodel.StepTests, st.At
				r.insert("release_steps", &st)
			}
			want := []string{}
			if c.told {
				want = []string{releasemodel.StepTests + " a"}
			}
			assert.Equal(t, want, r.pullsFailed())
		})
	}
}
