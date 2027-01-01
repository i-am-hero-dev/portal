package refresh_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release/model"
)

func TestTag_OnceForTheCommitThatMayShip(t *testing.T) {
	r, gh := released()
	gh.add("a", "feat: export (DEMO-1)")
	var saved []model.Step
	r.line, saved = acting{tagger: noTagger(t)}.run(t, r, gh)
	assert.Empty(t, saved, "nobody reviewed it")

	says(&r, ok("DEMO-1", "a"))
	r.line, saved = acting{tagger: tagger(t, "a", false, nil)}.run(t, r, gh)
	require.Len(t, saved, 1)
	st := saved[0]
	assert.Equal(t, []any{false, "https://github.com/acme/app/tree/release/" + sha("a"), []string{"DEMO-1"}}, []any{st.Failed, st.URL, st.Keys})
	r.line, saved = acting{kept: ofA(st), tagger: noTagger(t)}.run(t, r, gh)
	assert.Empty(t, saved, "once")
	r.tag, r.stepsAt = &st, []model.Step{st}
	assert.Equal(t, sha("a"), newSite(t, r).state().Tag.SHA)

	gh.add("b", "feat: import (DEMO-1)")
	says(&r, ok("DEMO-1", "b"))
	gh.checks[sha("b")] = nil
	r.line, saved = acting{kept: ofA(st), tagger: noTagger(t)}.run(t, r, gh)
	assert.Empty(t, saved, "its tests are not green")
	gh.checks[sha("b")] = []model.Check{passed("tests", "success")}
	_, saved = acting{kept: ofA(st), tagger: tagger(t, "b", false, nil)}.run(t, r, gh)
	require.Len(t, saved, 1)
	assert.Equal(t, sha("b"), saved[0].SHA)
}

func TestTag_NeverACommitThatIsLive(t *testing.T) {
	r, gh := reviewed()
	r.line = read(t, r, gh)
	newSite(t, r).deploys("acme/app", "a")
	r.line.Production = sha("a")
	gh.branch.Commits, gh.branch.Total = nil, 0
	_, saved := acting{tagger: noTagger(t)}.run(t, r, gh)
	assert.Empty(t, saved)
}

func TestTag_OffForARepoThatIsNotNamed(t *testing.T) {
	r, gh := reviewed()
	line, saved := acting{tagger: noTagger(t), tagRepos: []string{"acme/other"}}.run(t, r, gh)
	r.line = line
	offers(t, r, "a")
	assert.Empty(t, saved)
}

// A tag that led to no deploy, because the commit was on hold meanwhile or a newer
// run took its place, is put again. A deploy that failed waits for somebody.
func TestTag_AgainWhenNothingCameOfIt(t *testing.T) {
	r, gh := reviewed()
	r.line = read(t, r, gh)
	for name, tc := range map[string]struct {
		steps []model.Step
		put   bool
	}{
		"89 minutes": {steps: []model.Step{at(model.StepTag, "a", 89*time.Minute, false)}},
		"91 minutes": {steps: []model.Step{at(model.StepTag, "a", 91*time.Minute, false)}, put: true},
		"iamhero may not know yet that it is live":    {steps: []model.Step{at(model.StepTag, "a", 3*time.Hour, false), at(model.StepDeploy, "a", 0, false)}},
		"it was rolled back, and the hold is cleared": {steps: []model.Step{at(model.StepTag, "a", 3*time.Hour, false), at(model.StepDeploy, "a", 2*time.Hour, false)}, put: true},
		"its deploy failed":                           {steps: []model.Step{at(model.StepTag, "a", 3*time.Hour, false), at(model.StepDeploy, "a", 2*time.Hour, true)}},
	} {
		t.Run(name, func(t *testing.T) {
			gh := *gh
			m := noTagger(t)
			if tc.put {
				m = tagger(t, "a", true, nil)
			}
			_, saved := acting{kept: ofA(tc.steps...), tagger: m}.run(t, r, &gh)
			assert.Equal(t, tc.put, len(saved) == 1)
		})
	}
}
