package faults

import "testing"

// rule acts once, on the nth call that it matches.
type rule[C any] struct {
	left  int // calls until it acts; 0 = it did
	match func(C) bool
	act   func() error
}

// counted ends the test for an n that no call can be: the fault would never happen.
func counted(t testing.TB, n int) {
	t.Helper()
	if n < 1 {
		t.Fatalf("faults: the calls are counted from 1, got %d", n)
	}
}

// unmet fails the test for a rule that never acted: without its fault the test shows
// nothing.
func unmet[C any](t testing.TB, what string, rules []*rule[C]) {
	t.Helper()
	for _, r := range rules {
		if r.left > 0 {
			t.Errorf("faults: %s was to act, but %d more such calls were needed", what, r.left)
		}
	}
}

// due counts a call and returns what to do about it. The caller holds the lock of
// the rules, but not while it does it.
func due[C any](rules []*rule[C], call C) []func() error {
	var acts []func() error
	for _, r := range rules {
		if r.left == 0 || !r.match(call) {
			continue
		}
		if r.left--; r.left == 0 {
			acts = append(acts, r.act)
		}
	}
	return acts
}
