package model

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// A task whose commit one reviewer sent back is not approved by another one's ok, so it
// is not moved back to review either.
func TestBackReplaced_AnotherReviewersBack(t *testing.T) {
	t.Parallel()
	at := func(minute int) time.Time { return time.Date(2026, 12, 28, 18, minute, 0, 0, time.UTC) }
	x := strings.Repeat("a", 40)
	said := func(minute int, by, verdict string) *Comment {
		return &Comment{AuthorID: by, AuthorType: "agent", CreatedAt: at(minute), Review: &Review{Verdict: verdict, SHA: x}}
	}
	task := &Task{Status: StatusInProgress, StatusHistory: []StatusChange{
		{From: StatusReview, To: StatusInProgress, ChangedBy: "t#codex-1", ChangedAt: at(20), SentBackAt: x},
	}}
	for name, tc := range map[string]struct {
		ok    string
		moved bool
	}{
		"its reviewer":     {"t#codex-1", true},
		"another reviewer": {"t#codex-2", false},
	} {
		comments := []*Comment{said(19, "t#codex-1", ReviewBack), said(30, tc.ok, ReviewOK)}
		assert.Equal(t, tc.moved, task.BackReplaced(comments, PullHeads{}), name)
		assert.Equal(t, tc.moved, OKStandsOn(comments, []string{x}), name)
		assert.Equal(t, tc.moved, StandingBack(comments, x) == nil, name)
	}
}

// A review asked once more, with its reason, answers no back of another reviewer.
func TestStandingBack_ARepeatReviewAnswersNothing(t *testing.T) {
	t.Parallel()
	at := func(minute int) time.Time { return time.Date(2026, 12, 28, 18, minute, 0, 0, time.UTC) }
	x := strings.Repeat("a", 40)
	comments := []*Comment{
		{AuthorID: "t#codex-1", CreatedAt: at(20), Review: &Review{Verdict: ReviewBack, SHA: x}},
		{AuthorID: "t#codex-3", CreatedAt: at(25), Review: &Review{Verdict: ReviewBack, SHA: x}},
		{AuthorID: "t#codex-2", CreatedAt: at(30), Review: &Review{Verdict: ReviewOK, SHA: x, Again: "settled", StartedAt: at(27)}},
	}
	assert.Same(t, comments[1], StandingBack(comments, x))
}

// Of two backs that stand, the newest one is the one to fix.
func TestStandingBack_TheNewest(t *testing.T) {
	t.Parallel()
	at := func(minute int) time.Time { return time.Date(2026, 12, 28, 18, minute, 0, 0, time.UTC) }
	x := strings.Repeat("a", 40)
	said := func(who, v string, minute int) *Comment {
		return &Comment{AuthorID: who, CreatedAt: at(minute), Review: &Review{Verdict: v, SHA: x}}
	}
	first, second := said("t#a", ReviewBack, 1), said("t#b", ReviewBack, 2)
	assert.Same(t, second, StandingBack([]*Comment{first, second, said("t#c", ReviewOK, 3)}, x))
	assert.Same(t, second, StandingBack([]*Comment{first, second, said("t#a", ReviewOK, 3)}, x))
	assert.Same(t, first, StandingBack([]*Comment{first, second, said("t#b", ReviewOK, 3)}, x))
}
