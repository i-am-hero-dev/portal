package reaction

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// Agents do what this comment says, so the ok it names is put to the gate: it has
// to end the hold, and the ok it leaves out must not.
func TestNobodyText_WhatItNamesEndsTheHold(t *testing.T) {
	const (
		other = "an ok of another review on a1a1a1a1"
		later = "an ok of another review, given after this comment, on a1a1a1a1"
		codex = "an ok of Codex, given after this comment, on a1a1a1a1"
	)
	ended := time.Date(2026, 1, 2, 3, 30, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		review       string
		anyModel     bool
		merge, close string // what each waits for
		byOther      bool   // the ok of any other review does it for the merge
		closes       bool   // the named ok does it for the close
	}{
		"check":                   {review: tasktier.ReviewCheck, merge: other, close: other, byOther: true, closes: true},
		"check that Codex does":   {review: tasktier.ReviewCodex, anyModel: true, merge: other, close: other, byOther: true, closes: true},
		"the tier asks for Codex": {review: tasktier.ReviewCodex, merge: codex, close: codex, closes: true},
		"security":                {review: tasktier.ReviewSecurity, merge: later, close: "a security review of a new commit, or for a person", byOther: true},
	} {
		t.Run(name, func(t *testing.T) {
			r := rec(shaA, StateFailed)
			r.Review, r.AnyModel, r.EndedAt = tc.review, tc.anyModel, &ended
			text := nobodyText(&r)
			assert.Contains(t, text, "Merging it waits for "+tc.merge)
			assert.Equal(t, tc.merge == codex, strings.Contains(text, "It needs an ok of Codex of its own"))
			assert.Contains(t, text, "Closing waits for "+tc.close)

			// An ok from before is enough only where the text does not say "after".
			g, _ := gateOf(&world{noted: []string{shaA}}, r)
			h, err := g.MergeHold(t.Context(), demoTask(), "acme/shop", shaA, &Accepted{At: ended.Add(-time.Minute), CodexAt: ended.Add(-time.Minute)})
			require.NoError(t, err)
			assert.Equal(t, tc.merge == other, h.Why == "", h.Why)

			for _, byCodex := range []bool{true, false} {
				ok := &Accepted{At: ended.Add(time.Minute)}
				if byCodex {
					ok.CodexAt = ok.At
				}
				h, err = g.MergeHold(t.Context(), demoTask(), "acme/shop", shaA, ok)
				require.NoError(t, err)
				assert.Equal(t, byCodex || tc.byOther, h.Why == "", h.Why)

				author := "t#s1"
				if byCodex {
					author = "t#codex-1"
				}
				g.Said = spoken{{CreatedAt: ended.Add(time.Minute), AuthorID: author, Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: shaA}}}
				why, err := g.HoldsClose(t.Context(), demoTask())
				require.NoError(t, err)
				assert.Equal(t, tc.closes && (byCodex || tc.byOther), why == "", why)
			}
		})
	}
	advice := rec(shaA, StateFailed)
	advice.Holds = tasktier.HoldsNone
	assert.NotContains(t, nobodyText(&advice), "wait")
}

// The commit had a verdict already, so a new one gets the ok. It ends the hold only
// where the comment sends it: in place of the held one.
func TestNobodyText_WhereTheNewCommitGoes(t *testing.T) {
	ended := time.Date(2026, 1, 2, 3, 30, 0, 0, time.UTC)
	r := rec(shaA, StateFailed)
	r.CreatedAt, r.EndedAt = ended.Add(-time.Minute), &ended
	text := nobodyText(&r)
	assert.Contains(t, text, "take its place in acme/shop: push it to the same pull request while that is open, else to the branch a1a1a1a1 is on")
	assert.Contains(t, text, "It needs an ok of its own. A commit in another repo does not take its place, and none beside it does while a1a1a1a1 is the last commit of an open pull request.")

	on := func(repo string) deliverymodel.Commit { return deliverymodel.Commit{Repo: repo, SHA: shaB} }
	for name, tc := range map[string]struct {
		work  deliverymodel.Delivery
		holds bool
	}{
		"the same pull request":               {work: deliverymodel.Delivery{PRs: []deliverymodel.PR{openPR(1, shaB)}}},
		"the same repo, no open pull request": {work: deliverymodel.Delivery{Commits: []deliverymodel.Commit{on("acme/shop")}}},
		"beside the open pull request":        {work: deliverymodel.Delivery{PRs: []deliverymodel.PR{openPR(1, shaA)}, Commits: []deliverymodel.Commit{on("acme/shop")}}, holds: true},
		"another pull request beside it":      {work: deliverymodel.Delivery{PRs: []deliverymodel.PR{openPR(1, shaA), openPR(2, shaB)}}, holds: true},
		"another repo":                        {work: deliverymodel.Delivery{Commits: []deliverymodel.Commit{on("acme/other")}}, holds: true},
	} {
		t.Run(name, func(t *testing.T) {
			g, _ := gateOf(&world{record: &tc.work, noted: []string{shaA}}, r)
			g.Said = spoken{{CreatedAt: ended.Add(time.Minute), AuthorID: "t#s1", Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: shaB}}}
			why, err := g.HoldsClose(t.Context(), demoTask())
			require.NoError(t, err)
			assert.Equal(t, tc.holds, why != "", why)
		})
	}
}
