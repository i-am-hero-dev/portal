package refresh_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
)

// threeCommits are a and b of DEMO-1 and c of DEMO-2 on the busy main.
func threeCommits(t *testing.T) (records, *queue) {
	r, q := busy(t)
	q.push("a", "feat: export (DEMO-1)")
	q.push("b", "feat: more export (DEMO-1)")
	q.push("c", "feat: import (DEMO-2)")
	return r, q
}

func is(t *testing.T, st model.Step, commit, conclusion string) {
	t.Helper()
	require.Equal(t, []any{sha(commit), conclusion}, []any{st.SHA, st.Conclusion})
}

// What happened at a commit is not forgotten when another was tried since.
func TestTests_AnotherCommitTriedInBetween(t *testing.T) {
	for name, began := range map[string]bool{"its answer was lost too": false, "its tests started and failed": true} {
		t.Run(name, func(t *testing.T) {
			r, q := threeCommits(t)
			says(&r, ok("DEMO-1", "a"))
			q.err = release.ErrTestsUnsure
			a := readOne(t, &r, q, kept{})
			is(t, a, "a", "not_confirmed")

			says(&r, ok("DEMO-1", "b"))
			var b model.Step
			if began {
				q.err = nil
				_, saved := q.read(t, &r, startsOf(longAgo(a), nil, a))
				require.Len(t, saved, 2)
				b, a = saved[0], saved[1]
				is(t, b, "b", "started")
				q.end("failure")
				assert.Equal(t, []string{"a"}, q.removed)
			} else {
				b = readOne(t, &r, q, startsOf(longAgo(a), nil, a))
				is(t, b, "b", "not_confirmed")
			}

			r.marks = []model.Mark{holdsAt(t, r, "b")}
			q.err = release.ErrTestsUnsure
			second := readOne(t, &r, q, startsOf(longAgo(b), &a, a, b))
			is(t, second, "a", "no_answer")
			assert.True(t, second.Failed, "the second loss at a")
			assert.False(t, second.TagGone, "the attempt put the tag again")
			third := readOne(t, &r, q, startsOf(longAgo(second), &second, b, second))
			is(t, third, "a", "no_answer")
			assert.Equal(t, second.SeenAt, third.SeenAt, "told once")
		})
	}
}

// The start at b mends the refusal at a, told or not: the next failure at a is new.
func TestTests_AFailureAfterAnotherCommitStartedIsNew(t *testing.T) {
	for name, again := range map[string]error{"refused": errors.New("403"), "lost": release.ErrTestsUnsure} {
		t.Run(name, func(t *testing.T) {
			r, q := threeCommits(t)
			says(&r, ok("DEMO-1", "a"))
			q.err = errors.New("403")
			first := readOne(t, &r, q, kept{})
			require.True(t, first.Failed)

			says(&r, ok("DEMO-1", "b"))
			q.err = nil
			_, saved := q.read(t, &r, startsOf(longAgo(first), nil, first))
			require.Len(t, saved, 2)
			b, a := saved[0], saved[1]
			is(t, b, "b", "started")
			q.end("failure")
			r.marks = []model.Mark{holdsAt(t, r, "b")}

			q.err = again
			k := startsOf(longAgo(b), &a, a, b)
			k.after = []model.Step{b} // it started after the last attempt at a
			st := readOne(t, &r, q, k)
			require.Equal(t, sha("a"), st.SHA)
			assert.Equal(t, []any{again != release.ErrTestsUnsure, false}, []any{st.Failed, st.Before})
			assert.True(t, st.SeenAt.After(first.SeenAt))
		})
	}
}

// A start at an earlier commit mends nothing: the refusal at b stays one failure.
func TestTests_AFailureAfterAnEarlierCommitStartedIsTheSame(t *testing.T) {
	r, q := threeCommits(t)
	says(&r, ok("DEMO-1", "b"))
	q.err = errors.New("403")
	first := readOne(t, &r, q, kept{})
	require.Equal(t, []any{sha("b"), true}, []any{first.SHA, first.Failed})

	hold := holdsAt(t, r, "b")
	r.marks = []model.Mark{hold}
	says(&r, ok("DEMO-1", "a"))
	q.err = nil
	_, saved := q.read(t, &r, startsOf(longAgo(first), nil, first))
	require.Len(t, saved, 2)
	a, b := saved[0], saved[1]
	is(t, a, "a", "started")
	q.end("failure")
	clears(t, r, owner(), hold, "Alice", false)
	r.marks = nil

	q.err = release.ErrTestsUnsure
	k := startsOf(longAgo(a), &b, b, a)
	k.after = []model.Step{a}
	st := readOne(t, &r, q, k)
	assert.Equal(t, []any{sha("b"), false, true}, []any{st.SHA, st.Failed, st.Before}, "the refusal is still to be told")
	assert.Equal(t, first.SeenAt, st.SeenAt)
}
