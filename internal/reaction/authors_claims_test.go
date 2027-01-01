package reaction_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
)

// A session has one open interval at a time, so both commits lie outside those of
// their tasks. The claims cover them.
func TestAuthors_OneSessionHeldTwoTasks(t *testing.T) {
	claimA, claimB, releaseA, releaseB := clock(3, 24, 4), clock(3, 24, 58), clock(3, 28, 17), clock(3, 38, 5)
	commitA, commitB := clock(3, 27, 51), clock(3, 37, 29)
	const gpt = "gpt-6.3-astra"
	whole := used(codex, said(claimA, gpt), said(commitA, gpt), said(commitB, gpt), said(clock(3, 39, 0), gpt))
	for name, usage := range map[string][]eventmodel.SessionUsage{"all usage is there": {whole}, "no usage arrived": nil} {
		t.Run(name, func(t *testing.T) {
			a := held{intervals: []eventmodel.Interval{interval(codex, claimA, claimB)}, claims: []taskmodel.ClaimSpan{claim(codex, claimA, releaseA)}, usage: usage}
			b := held{intervals: []eventmodel.Interval{interval(codex, claimB, releaseA)}, claims: []taskmodel.ClaimSpan{claim(codex, claimB, releaseB)}, usage: usage}
			for commit, h := range map[time.Time]*held{commitA: &a, commitB: &b} {
				got, err := h.pick(t, commit)
				require.NoError(t, err)
				assert.Equal(t, sonnet, got)
				h.claims = nil
				_, err = h.pick(t, commit)
				require.ErrorIs(t, err, reaction.ErrPickUnknown, "the intervals alone do not tell")
			}
		})
	}
}

func TestClaudePick_WorkAfterTheIntervalEnded(t *testing.T) {
	from, second, commit, to := clock(3, 0, 0), clock(3, 1, 0), clock(3, 30, 0), clock(3, 40, 0)
	early, late, last := said(from.Add(time.Second), opus), clock(3, 20, 0), said(clock(3, 41, 0), opus)
	for name, tc := range map[string]struct {
		between []eventmodel.UsageEntry
		want    string
	}{
		"only Opus":              {[]eventmodel.UsageEntry{said(commit, opus)}, sonnet},
		"Sonnet answered":        {[]eventmodel.UsageEntry{said(late, sonnet), said(commit, opus)}, fable},
		"a helper was Sonnet":    {[]eventmodel.UsageEntry{helped(late, sonnet), said(commit, opus)}, fable},
		"Sonnet and Fable, both": {[]eventmodel.UsageEntry{helped(late, sonnet), said(late, fable), said(commit, opus)}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			h := held{
				intervals: []eventmodel.Interval{interval(claude, from, second)}, claims: []taskmodel.ClaimSpan{claim(claude, from, to)},
				usage: []eventmodel.SessionUsage{used(claude, append(append([]eventmodel.UsageEntry{early}, tc.between...), last)...)},
			}
			got, err := h.pick(t, commit)
			assert.Equal(t, tc.want, got)
			if tc.want == "" {
				require.ErrorIs(t, err, reaction.ErrPickNobody)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestAuthors_ClaimEvidence(t *testing.T) {
	from, to := clock(3, 0, 0), clock(3, 40, 0)
	all := []eventmodel.SessionUsage{used(claude, said(from, opus), said(clock(3, 39, 0), opus), said(clock(3, 45, 0), opus))}
	mine := []taskmodel.ClaimSpan{claim(claude, from, to)}
	for name, tc := range map[string]struct {
		h      held
		commit time.Time
		known  bool
	}{
		"a minute after the release":           {held{claims: mine, usage: all}, to.Add(time.Minute), true},
		"later than that":                      {held{claims: mine, usage: all}, to.Add(61 * time.Second), false},
		"a minute before the claim":            {held{claims: mine, usage: all}, from.Add(-time.Minute), true},
		"earlier than that":                    {held{claims: mine, usage: all}, from.Add(-61 * time.Second), false},
		"no answer in the ten minutes before":  {held{claims: mine, usage: all}, clock(3, 30, 0), false},
		"the usage ends before the release":    {held{claims: mine, usage: []eventmodel.SessionUsage{used(claude, said(from, opus), said(clock(3, 30, 0), opus))}}, clock(3, 30, 0), false},
		"no usage of a Claude session":         {held{claims: mine}, clock(3, 39, 0), false},
		"nobody knows whose claim it was":      {held{claims: []taskmodel.ClaimSpan{{ActorID: "tok", From: from, To: to, Own: true}}, usage: all}, clock(3, 39, 0), false},
		"such a claim does not hide the known": {held{claims: append([]taskmodel.ClaimSpan{{ActorID: "tok", From: from, To: to}}, mine...), usage: all}, clock(3, 39, 0), true},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := tc.h.authors(t, tc.commit)
			if !tc.known {
				require.ErrorIs(t, err, reaction.ErrAuthorUnknown)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, []string{opus}, got.Main)
		})
	}
}
