package refresh_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/utc"
)

func TestTests_AReviewedCommitGetsItsOwnRunOnABusyBranch(t *testing.T) {
	r, q := busy(t)
	q.push("a", "feat: export (DEMO-1)")
	says(&r, ok("DEMO-1", "a"))
	_, saved := q.read(t, &r, kept{})
	assert.Empty(t, saved)
	assert.Empty(t, q.begun, "its own run still waits in the queue")

	q.push("b", "feat: import (DEMO-2)")
	got, saved := q.read(t, &r, kept{})
	assert.Empty(t, got)
	assert.Equal(t, []string{"main-tests.yml a"}, q.begun, "the push of b threw its run out")
	require.Len(t, saved, 1)
	start := saved[0]

	for _, letter := range []string{"c", "d", "e"} {
		q.push(letter, "feat: import (DEMO-2)")
		got, saved = q.read(t, &r, startsOf(longAgo(start), &start, start))
		assert.Empty(t, got)
		assert.Empty(t, saved)
	}
	assert.Len(t, q.begun, 1, "one start, however many pushes follow")
	assert.Equal(t, release.TestRun{SHA: sha("a"), Ref: "ci/" + sha("a"), Dispatched: true, Status: "in_progress"}, q.runs[3], "no push throws it out")

	hold := holdsAt(t, r, "a")
	r.marks = []model.Mark{hold}
	q.end("success")
	line, saved := acting{tagger: noTagger(t)}.run(t, r, q.main)
	r.line = line
	offers(t, r, "")
	assert.Empty(t, saved, "green, but put on hold while the tests ran")

	clears(t, r, owner(), hold, "Alice", false)
	r.marks = nil
	line, saved = acting{kept: startsOf(longAgo(start), &start, start), tagger: tagger(t, "a", false, nil), tester: q.github()}.run(t, r, q.main)
	r.line = line
	offers(t, r, "a")
	require.Len(t, saved, 1)
	assert.Equal(t, model.StepTag, saved[0].Name)
	assert.Len(t, q.begun, 1)
}

// holdsAt is the mark that a hold of the owner on the commit stores.
func holdsAt(t *testing.T, r records, letter string) model.Mark {
	t.Helper()
	s := newSite(t, r)
	s.adds(func(m *model.Mark) bool { return m.Kind == model.KindHold && m.SHA == sha(letter) })
	m, err := s.svc.Hold(owner(), project, sha(letter), "count the rows first")
	require.NoError(t, err)
	return *m
}

func TestTests_OneStartedRunAtATime(t *testing.T) {
	r, q := busy(t)
	q.push("a", "feat: export (DEMO-1)")
	q.push("b", "feat: more export (DEMO-1)")
	says(&r, ok("DEMO-1", "a"))
	_, saved := q.read(t, &r, kept{})
	require.Len(t, saved, 1)
	a := saved[0]
	q.push("c", "feat: import (DEMO-2)")
	says(&r, ok("DEMO-1", "b"))
	q.read(t, &r, startsOf(longAgo(a), nil, a))
	assert.Equal(t, []string{"main-tests.yml a"}, q.begun, "b waits for the run of a")

	q.end("failure")
	_, saved = q.read(t, &r, startsOf(longAgo(a), nil, a))
	assert.Equal(t, []string{"main-tests.yml a", "main-tests.yml b"}, q.begun)
	assert.Equal(t, []string{"a"}, q.removed, "the tag of the run that ended")
	require.Len(t, saved, 2)
	assert.Equal(t, []any{sha("a"), true}, []any{saved[1].SHA, saved[1].TagGone}, "and that is kept")
	b := saved[0]

	q.end("cancelled")
	q.read(t, &r, startsOf(longAgo(b), &b, b))
	assert.Len(t, q.begun, 2, "a run that somebody cancelled is not started again")
}

func TestTests_ThatDoNotStartAreToldOnceAndTriedLater(t *testing.T) {
	r, q := busy(t)
	q.push("a", "feat: export (DEMO-1)")
	q.push("b", "feat: import (DEMO-2)")
	says(&r, ok("DEMO-1", "a"))
	q.err = errors.New("no permission")
	_, saved := q.read(t, &r, kept{})
	require.Len(t, saved, 1)
	first := saved[0]
	assert.Equal(t, []any{true, "not_started", []string{"DEMO-1"}}, []any{first.Failed, first.Conclusion, first.Keys})
	_, saved = q.read(t, &r, startsOf(&first, &first, first))
	assert.Empty(t, saved, "not tried again at once")
	_, saved = q.read(t, &r, startsOf(longAgo(first), &first, first))
	require.Len(t, saved, 1)
	again := saved[0]
	assert.True(t, again.At.After(utc.Now().Add(-time.Minute)))
	assert.Equal(t, first.SeenAt, again.SeenAt, "the orchestrator is told once")

	q.err = nil
	_, saved = q.read(t, &r, startsOf(longAgo(again), &again, again))
	require.NotEmpty(t, saved)
	assert.False(t, saved[0].Failed)
	assert.Len(t, q.begun, 1)
}

// Between two starts others were tried: the tags of all of them go.
func TestTests_TheTagsOfAllEarlierStartsAreRemoved(t *testing.T) {
	r, q := busy(t)
	q.push("a", "feat: export (DEMO-1)")
	q.push("b", "feat: more export (DEMO-1)")
	says(&r, ok("DEMO-1", "a"))
	_, saved := q.read(t, &r, kept{})
	require.Len(t, saved, 1)
	a := saved[0]
	q.push("c", "feat: still more export (DEMO-1)")
	q.end("failure")
	says(&r, ok("DEMO-1", "b"))
	q.err = errors.New("refused")
	_, saved = q.read(t, &r, startsOf(longAgo(a), nil, a))
	require.Len(t, saved, 1)
	b := saved[0]
	q.push("d", "feat: and more export (DEMO-1)")
	says(&r, ok("DEMO-1", "c"))
	_, saved = q.read(t, &r, startsOf(longAgo(b), nil, a, b))
	require.Len(t, saved, 1)
	c := saved[0]
	q.read(t, &r, startsOf(longAgo(c), &c, a, b, c))
	assert.Empty(t, q.removed, "nothing took the place of the first run")

	q.err = nil
	_, saved = q.read(t, &r, startsOf(longAgo(c), &c, a, b, c))
	assert.Equal(t, []string{"main-tests.yml a", "main-tests.yml c"}, q.begun)
	assert.ElementsMatch(t, []string{"a", "b"}, q.removed)
	require.Len(t, saved, 3)
	c, a, b = saved[0], saved[1], saved[2]

	q.end("failure")
	q.push("e", "fix: export (DEMO-1)")
	q.push("f", "feat: import (DEMO-2)")
	says(&r, ok("DEMO-1", "e"))
	q.read(t, &r, startsOf(longAgo(c), nil, a, b, c))
	assert.Len(t, q.begun, 3)
	assert.ElementsMatch(t, []string{"a", "b", "c"}, q.removed, "each is removed once")
}

func TestTests_OffForARepoThatIsNotNamed(t *testing.T) {
	r, q := busy(t)
	q.push("a", "feat: export (DEMO-1)")
	q.push("b", "feat: import (DEMO-2)")
	says(&r, ok("DEMO-1", "a"))
	_, saved := acting{tester: q.github(), workflow: map[string]string{"acme/other": "main-tests.yml"}}.run(t, r, q.main)
	assert.Empty(t, saved)
	assert.Empty(t, q.begun)
}
