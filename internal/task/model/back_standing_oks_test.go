package model

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func saidAt(minute int, by, verdict, sha string) *Comment {
	return &Comment{AuthorID: by, CreatedAt: time.Date(2026, 12, 28, 18, minute, 0, 0, time.UTC), Review: &Review{Verdict: verdict, SHA: sha}}
}

// An ok answers a back only with the full id of the commit, in any case of letters.
func TestStandingBack_AShortOkAnswersNothing(t *testing.T) {
	t.Parallel()
	one, two := "abcdef1"+strings.Repeat("1", 33), "abcdef1"+strings.Repeat("2", 33)
	for name, tc := range map[string]struct {
		ok      string
		answers bool
	}{
		"the common prefix":      {"abcdef1", false},
		"one digit short":        {one[:39], false},
		"one digit too long":     {one + "1", false},
		"the other commit":       {two, false},
		"empty":                  {"", false},
		"the full id":            {one, true},
		"the full id, uppercase": {strings.ToUpper(one), true},
	} {
		said := []*Comment{saidAt(1, "t#a", ReviewBack, one), saidAt(2, "t#a", ReviewOK, tc.ok)}
		assert.Equal(t, tc.answers, StandingBack(said, one) == nil, name)
	}
}

// Two heads with one beginning, each sent back: an ok of that beginning frees neither.
func TestStandingBack_AShortOkFreesNeitherHead(t *testing.T) {
	t.Parallel()
	one, two := "abcdef1"+strings.Repeat("1", 33), "abcdef1"+strings.Repeat("2", 33)
	said := []*Comment{
		saidAt(1, "t#a", ReviewBack, one), saidAt(2, "t#a", ReviewBack, two),
		saidAt(3, "t#b", ReviewOK, one), saidAt(4, "t#b", ReviewOK, two),
		saidAt(5, "t#a", ReviewOK, "abcdef1"),
	}
	assert.Same(t, said[0], StandingBack(said, one))
	assert.Same(t, said[1], StandingBack(said, two))
}

// An imported back does not void an ok that the round limit asked for.
func TestLeavesBack_AnImportedBack(t *testing.T) {
	t.Parallel()
	x := strings.Repeat("a", 40)
	back := saidAt(1, "t#a", ReviewBack, x)
	turned := func() *Review { return &Review{Verdict: ReviewOK, SHA: x, WasBack: true} }
	assert.True(t, turned().LeavesBack([]*Comment{back}, x, "t#b"))
	back.MergedFrom = "DEMO-9"
	assert.False(t, turned().LeavesBack([]*Comment{back}, x, "t#b"))
}

// What a merge brought from another task neither holds a commit here nor frees it.
func TestStandingBack_ImportedVerdictsDecideNothing(t *testing.T) {
	t.Parallel()
	x := strings.Repeat("a", 40)
	imported := func(c *Comment) *Comment { c.MergedFrom = "DEMO-9"; return c }
	assert.Nil(t, StandingBack([]*Comment{saidAt(1, "t#b", ReviewOK, x), imported(saidAt(2, "t#a", ReviewBack, x))}, x))
	own := saidAt(1, "t#a", ReviewBack, x)
	assert.Same(t, own, StandingBack([]*Comment{own, imported(saidAt(2, "t#a", ReviewOK, x))}, x))
}

// An ok on one head does not move the task on while another head of it is sent back.
func TestBackReplaced_AStandingBackOnAnotherHead(t *testing.T) {
	t.Parallel()
	one, two := strings.Repeat("a", 40), strings.Repeat("b", 40)
	task := &Task{Status: StatusInProgress, StatusHistory: []StatusChange{{
		From: StatusReview, To: StatusInProgress, ChangedBy: "t#a", ChangedAt: time.Date(2026, 12, 28, 18, 3, 0, 0, time.UTC), SentBackAt: one,
	}}}
	said := []*Comment{
		saidAt(1, "t#b", ReviewBack, two), saidAt(2, "t#c", ReviewOK, two),
		saidAt(3, "t#a", ReviewBack, one), saidAt(4, "t#a", ReviewOK, one),
	}
	assert.False(t, task.BackReplaced(said, PullHeads{Last: []string{one, two}}))
	assert.False(t, task.BackReplaced(said, PullHeads{Last: []string{one}, Replaced: map[string][]string{strings.Repeat("c", 40): {two}}}))
	said = append(said, saidAt(5, "t#b", ReviewOK, two))
	assert.True(t, task.BackReplaced(said, PullHeads{Last: []string{one, two}}))
}
