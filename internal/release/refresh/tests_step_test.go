package refresh_test

import (
	"testing"
	"time"

	"iamhero.dev/internal/release/model"
)

// busy is main where x is being tested, DEMO-1 has a reviewer and DEMO-2 has none.
func busy(t *testing.T) (records, *queue) {
	r, gh := released()
	q := &queue{t: t, main: gh}
	q.add(sha("9"), false)
	return r, q
}

// read is one read with the tests on. It returns the letter of the candidate after it
// and the steps that it saved.
func (q *queue) read(t *testing.T, r *records, k kept) (string, []model.Step) {
	t.Helper()
	line, saved := acting{kept: k, tester: q.github()}.run(t, *r, q.main)
	r.line = line
	got, _ := ask(t, *r)
	return got, saved
}

// startsOf are the kept starts when last is the newest and own the one at its commit.
func startsOf(last, own *model.Step, all ...model.Step) kept {
	k := kept{of: map[string][]model.Step{}, last: last, starts: all}
	if own != nil {
		k.of[own.SHA] = []model.Step{*own}
	}
	return k
}

// longAgo has a start an hour ago, so that only the runs keep back another.
func longAgo(s model.Step) *model.Step {
	s.At = s.At.Add(-time.Hour)
	return &s
}
