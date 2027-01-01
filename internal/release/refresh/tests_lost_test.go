package refresh_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
)

// lostAtA is main with a reviewed commit that waits only for its tests.
func lostAtA(t *testing.T) (records, *queue) {
	r, q := busy(t)
	q.push("a", "feat: export (DEMO-1)")
	q.push("b", "feat: import (DEMO-2)")
	says(&r, ok("DEMO-1", "a"))
	return r, q
}

// readOne is one read that saves one start.
func readOne(t *testing.T, r *records, q *queue, k kept) model.Step {
	t.Helper()
	_, saved := q.read(t, r, k)
	require.NotEmpty(t, saved)
	return saved[0]
}

// GitHub took the start, but its answer was lost: the run ends green before the
// next read, when the commit lacks no tests any more.
func TestTests_AStartWhoseAnswerWasLostIsFound(t *testing.T) {
	for name, told := range map[string]bool{"not confirmed": false, "told as failed": true} {
		t.Run(name, func(t *testing.T) {
			r, q := lostAtA(t)
			q.lost = true
			st := readOne(t, &r, q, kept{})
			assert.Equal(t, []any{false, "not_confirmed"}, []any{st.Failed, st.Conclusion}, "nobody is told of a failure that may be none")
			if told {
				st.Failed, st.Conclusion = true, "no_answer"
			}
			q.end("success")
			got, saved := q.read(t, &r, startsOf(&st, &st, st))
			assert.Equal(t, "a", got)
			require.Len(t, saved, 1)
			assert.Equal(t, []any{false, "started"}, []any{saved[0].Failed, saved[0].Conclusion})
			q.read(t, &r, startsOf(longAgo(saved[0]), &saved[0], saved[0]))
			assert.Len(t, q.begun, 1)
		})
	}
}

func TestTests_ALostAnswerWithoutARunIsAFailureTheSecondTime(t *testing.T) {
	r, q := lostAtA(t)
	q.err = release.ErrTestsUnsure
	first := readOne(t, &r, q, kept{})
	assert.False(t, first.Failed)
	second := readOne(t, &r, q, startsOf(longAgo(first), &first, first))
	assert.Equal(t, []any{true, "no_answer"}, []any{second.Failed, second.Conclusion})
	third := readOne(t, &r, q, startsOf(longAgo(second), &second, second))
	assert.Equal(t, []any{true, "no_answer"}, []any{third.Failed, third.Conclusion})
	assert.Equal(t, second.SeenAt, third.SeenAt, "the orchestrator is told once")
}

// A refusal is no lost answer: the first loss after it is not confirmed yet.
func TestTests_ALostAnswerAfterARefusal(t *testing.T) {
	r, q := lostAtA(t)
	refused := errors.New("403")
	var first, last *model.Step
	for i, c := range []struct {
		err          error
		failed       bool
		conclusion   string
		failedBefore bool
	}{
		{refused, true, "not_started", false},
		{release.ErrTestsUnsure, false, "not_confirmed", true},
		{refused, true, "not_started", false},
		{release.ErrTestsUnsure, false, "not_confirmed", true},
		{release.ErrTestsUnsure, true, "no_answer", false},
		{release.ErrTestsUnsure, true, "no_answer", false},
		{refused, true, "not_started", false},
	} {
		q.err = c.err
		k := kept{}
		if last != nil {
			k = startsOf(longAgo(*last), last, *last)
		}
		st := readOne(t, &r, q, k)
		assert.Equal(t, []any{c.failed, c.conclusion, c.failedBefore}, []any{st.Failed, st.Conclusion, st.Before}, i)
		last = &st
		if first == nil {
			first = last
		}
		assert.Equal(t, first.SeenAt, st.SeenAt, "one failure until the tests start")
	}

	q.err, q.lost = nil, true
	st := readOne(t, &r, q, startsOf(longAgo(*last), last, *last))
	assert.Equal(t, "not_confirmed", st.Conclusion)
	q.end("success")
	got, saved := q.read(t, &r, startsOf(&st, &st, st))
	assert.Equal(t, "a", got)
	require.Len(t, saved, 1)
	assert.Equal(t, []any{false, "started", false}, []any{saved[0].Failed, saved[0].Conclusion, saved[0].Before})
	assert.Len(t, q.begun, 1)
}
