package refresh_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
)

// The check before the deploy failed: more tags would fail the same way.
func TestTag_NotAgainAfterACheckThatFailed(t *testing.T) {
	r, gh := reviewed()
	steps := ofA(at(model.StepTag, "a", 3*time.Hour, false), at(model.StepDeployCheck, "a", 3*time.Hour, true))
	_, saved := acting{kept: steps, tagger: noTagger(t)}.run(t, r, gh)
	assert.Empty(t, saved)
}

func TestTag_ThatFailedIsAFailedStepAndTriedLater(t *testing.T) {
	r, gh := reviewed()
	refused := errors.New("the App may not write")
	var saved []model.Step
	r.line, saved = acting{tagger: tagger(t, "a", false, refused)}.run(t, r, gh)
	require.Len(t, saved, 1)
	st := saved[0]
	assert.Equal(t, []any{true, "not_tagged", "", []string{"DEMO-1"}}, []any{st.Failed, st.Conclusion, st.URL, st.Keys})

	r.line, saved = acting{kept: ofA(st), tagger: tagger(t, "a", false, refused)}.run(t, r, gh)
	assert.Empty(t, saved, "told once")

	_, saved = acting{kept: ofA(st), tagger: tagger(t, "a", false, nil)}.run(t, r, gh)
	require.Len(t, saved, 1)
	assert.False(t, saved[0].Failed)
}

// The tag of a failed, then b was the candidate, then a is it again and fails in
// the same way. That is a new failure when b got its tag, and told once.
func TestTag_ThatFailsAgainAfterAnotherCommit(t *testing.T) {
	for name, c := range map[string]struct {
		err   error // of the tag of b
		ran   bool  // its run came all the same
		isNew bool
	}{
		"which got its tag":                {isNew: true},
		"whose tag only its run shows":     {err: errors.New("bad gateway"), ran: true, isNew: true},
		"whose tag failed for this reason": {err: errors.New("the App may not write")},
	} {
		t.Run(name, func(t *testing.T) {
			r, gh := reviewed()
			refused := errors.New("the App may not write")
			var saved []model.Step
			r.line, saved = acting{tagger: tagger(t, "a", false, refused)}.run(t, r, gh)
			require.Len(t, saved, 1)
			first := saved[0]
			require.True(t, first.Failed)

			gh.add("b", "feat: import (DEMO-1)")
			says(&r, ok("DEMO-1", "b"))
			r.line, saved = acting{kept: ofA(first), tagger: tagger(t, "b", false, c.err)}.run(t, r, gh)
			require.Len(t, saved, 1)
			ofB := []model.Step{saved[0]}
			if c.ran {
				ofB = append(ofB, at("deploy-check", "b", -time.Second, false))
			}
			r.tag, r.stepsAt = &ofB[0], ofB
			require.Equal(t, sha("b"), newSite(t, r).state().Tag.SHA)

			gh.checks[sha("b")] = nil
			steps := kept{of: map[string][]model.Step{sha("a"): {first}, sha("b"): ofB}, tags: ofB[:1]}
			r.line, saved = acting{kept: steps, tagger: tagger(t, "a", false, refused)}.run(t, r, gh)
			require.Len(t, saved, 1)
			second := saved[0]
			assert.True(t, second.At.After(first.At))
			assert.Equal(t, c.isNew, second.SeenAt.After(first.SeenAt), "told")
			r.tag, r.stepsAt = &second, []model.Step{second}
			tag := newSite(t, r).state().Tag
			assert.Equal(t, sha("a"), tag.SHA, "the card shows the tag tried last")
			assert.True(t, tag.Failed)

			_, saved = acting{kept: ofA(second), tagger: tagger(t, "a", false, refused)}.run(t, r, gh)
			assert.Empty(t, saved, "told once")
		})
	}
}

// refs is GitHub that keeps the tag: only a tag that was not there starts a run.
type refs struct {
	there bool
	runs  int
	fail  string // "before" or "after" the old tag is removed, or the answer is "lost"
}

func (g *refs) take(_ context.Context, _ string, _ bson.ObjectID, _, _ string, again bool) error {
	if g.fail == "before" {
		return errors.New("no token")
	}
	bad := errors.New("bad gateway")
	if again {
		g.there, bad = false, release.ErrOldTagGone
	}
	if g.fail == "after" {
		return bad
	}
	if !g.there {
		g.there = true
		g.runs++
	}
	if g.fail == "lost" {
		return bad
	}
	return nil
}

// tagRead reads with gh taking the tags; a saved tag step takes the place of last.
func tagRead(t *testing.T, r *records, gh *mainBranch, hub *refs, last *model.Step, others ...model.Step) *model.Step {
	t.Helper()
	steps := ofA(others...)
	if last != nil {
		steps = ofA(append(others, *last)...)
	}
	line, saved := acting{kept: steps, tagger: taggerBy(t, hub.take)}.run(t, *r, gh)
	r.line = line
	if len(saved) == 0 {
		return last
	}
	require.Len(t, saved, 1)
	return &saved[0]
}

// Putting the tag again failed. The next read starts a run all the same, but not
// a second one when GitHub had taken the tag.
func TestTag_AgainAfterAFailureStartsOneRun(t *testing.T) {
	for name, fails := range map[string][]string{
		"before the removal": {"before", "before"}, "after it": {"after", "after"}, "the answer is lost": {"lost", "before", "lost"},
		"first before, then lost": {"before", "lost"},
	} {
		t.Run(name, func(t *testing.T) {
			r, gh := reviewed()
			hub := &refs{}
			st := tagRead(t, &r, gh, hub, nil)
			require.Equal(t, 1, hub.runs)

			st.At = st.At.Add(-91 * time.Minute)
			var seen time.Time
			for i, how := range fails {
				hub.fail = how
				st = tagRead(t, &r, gh, hub, st)
				require.True(t, st.Failed)
				if i == 0 {
					seen = st.SeenAt
				}
				require.Equal(t, seen, st.SeenAt, "told once")
			}
			hub.fail = ""
			st = tagRead(t, &r, gh, hub, st)
			assert.Equal(t, 2, hub.runs, "one new run")
			assert.False(t, st.Failed)
			tagRead(t, &r, gh, hub, st)
			assert.Equal(t, 2, hub.runs, "it has 90 minutes")
		})
	}
}
