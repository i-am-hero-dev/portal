package reaction

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/tasktier"
)

func TestNextReviewerIsAnotherModel(t *testing.T) {
	for name, tc := range map[string]struct {
		authors Authors
		tried   []string
		want    string
	}{
		"opus wrote it":             {Authors{Main: []string{"claude-opus-5-6"}}, nil, "claude-sonnet-5-6"},
		"an older opus is opus too": {Authors{Main: []string{"claude-opus-5-5[1m]"}}, nil, "claude-sonnet-5-6"},
		"sonnet wrote it":           {Authors{Main: []string{"claude-sonnet-5-6"}}, nil, "claude-opus-5-6"},
		"codex wrote it":            {Authors{Main: []string{"gpt-5-codex"}}, nil, "claude-opus-5-6"},
		"the first one failed":      {Authors{Main: []string{"claude-opus-5-6"}}, []string{"claude-sonnet-5-6"}, "claude-fable-5-2"},
		"a helper comes last":       {Authors{Main: []string{"claude-opus-5-6"}, Helpers: []string{"claude-sonnet-5-6"}}, nil, "claude-fable-5-2"},
		"a helper when nobody else is left": {
			Authors{Main: []string{"claude-opus-5-6"}, Helpers: []string{"claude-sonnet-5-6"}}, []string{"claude-fable-5-2"}, "claude-sonnet-5-6",
		},
		"all wrote it": {Authors{Main: []string{"claude-opus-5-6", "claude-sonnet-5-6", "claude-fable-5-2"}}, nil, ""},
	} {
		t.Run(name, func(t *testing.T) { assert.Equal(t, tc.want, NextReviewer(tc.authors, tc.tried)) })
	}
}

func TestOnlyAnOKLetsGo(t *testing.T) {
	for _, state := range []string{StateRequested, StateBack, StateFailed, StateExpired} {
		r := Record{State: state, Holds: tasktier.HoldsBoth}
		assert.True(t, r.HoldsMerge(), state)
		assert.True(t, r.HoldsClose(), state)
	}
	ok := Record{State: StateOK, Holds: tasktier.HoldsBoth}
	assert.False(t, ok.HoldsMerge())
	assert.False(t, ok.HoldsClose())
	stale := Record{State: StateBack, Holds: tasktier.HoldsBoth, Stale: true}
	assert.False(t, stale.HoldsMerge(), "a newer commit replaced it")
	merge := Record{State: StateBack, Holds: tasktier.HoldsMerge}
	assert.True(t, merge.HoldsMerge())
	assert.False(t, merge.HoldsClose())
}

func TestStrictest(t *testing.T) {
	assert.Equal(t, tasktier.HoldsBoth, Strictest(tasktier.HoldsMerge, tasktier.HoldsClose))
	assert.Equal(t, tasktier.HoldsMerge, Strictest(tasktier.HoldsNone, tasktier.HoldsMerge))
	assert.Equal(t, tasktier.HoldsBoth, Strictest(tasktier.HoldsBoth, tasktier.HoldsNone))
	assert.Equal(t, tasktier.HoldsNone, Strictest(tasktier.HoldsNone, tasktier.HoldsNone))
}

func TestSameCommit(t *testing.T) {
	full := "1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d"
	assert.True(t, SameCommit(full, "1A2B3C4D"))
	assert.False(t, SameCommit(full, "1a2b3c"), "too short to tell")
	assert.False(t, SameCommit(full, ""))
	r := Record{SHA: full, Commits: []string{"99887766aa", full}}
	assert.True(t, r.names("99887766"))
	assert.False(t, r.names("12345678"))
}
