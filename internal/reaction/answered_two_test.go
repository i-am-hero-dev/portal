package reaction

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// One hand-over named two last commits, A and B, and nobody gave the verdict of either
// check. Other reviewers speak about both, one after the other.
func TestHoldsClose_TwoCommitsWithoutAReviewer(t *testing.T) {
	const fix, other = "cccccccccccccccccccccccccccccccccccccccc", "dddddddddddddddddddddddddddddddddddddddd"
	at := func(m int) time.Time { return time.Date(2026, 1, 2, 3, m, 0, 0, time.UTC) }
	said := func(m int, verdict, sha string) *taskmodel.Comment {
		return &taskmodel.Comment{CreatedAt: at(m), AuthorID: "t#s1", Review: &taskmodel.Review{Verdict: verdict, SHA: sha}}
	}
	named := func(m int, shas ...string) *taskmodel.Comment {
		c := &taskmodel.Comment{CreatedAt: at(m), Report: &taskmodel.Report{}}
		for _, s := range shas {
			c.Report.Commits = append(c.Report.Commits, taskmodel.CommitRef{SHA: s})
		}
		return c
	}
	const ok, back = taskmodel.ReviewOK, taskmodel.ReviewBack
	elsewhere := &deliverymodel.Delivery{Commits: []deliverymodel.Commit{{Repo: "acme/other", SHA: other}}}
	const newer = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	for name, tc := range map[string]struct {
		said           spoken
		record         *deliverymodel.Delivery
		holdsA, holdsB bool
	}{
		"ok on A, then on B":            {said: spoken{named(9, shaA, shaB), said(40, ok, shaA), said(41, ok, shaB)}},
		"ok on B, then on A":            {said: spoken{named(9, shaA, shaB), said(40, ok, shaB), said(41, ok, shaA)}},
		"both before the checks ended":  {said: spoken{named(9, shaA, shaB), said(15, ok, shaA), said(16, ok, shaB)}},
		"only B has an ok":              {said: spoken{named(9, shaA, shaB), said(41, ok, shaB)}, holdsA: true},
		"A was sent back after its ok":  {said: spoken{named(9, shaA, shaB), said(40, ok, shaA), said(41, back, shaA), said(42, ok, shaB)}, holdsA: true},
		"a back that names no commit":   {said: spoken{named(9, shaA, shaB), said(40, ok, shaA), said(41, back, ""), said(42, ok, shaB)}, holdsA: true},
		"A has a new ok after the back": {said: spoken{named(9, shaA, shaB), said(40, ok, shaA), said(41, back, shaA), said(42, ok, shaA), said(43, ok, shaB)}},
		"an ok on a fix, then on another repo": {record: elsewhere,
			said: spoken{named(9, shaA, shaB), named(35, fix), said(40, ok, fix), named(41, other), said(42, ok, other)}},
		"work after the fix was sent back, ok on another repo": {record: elsewhere, holdsA: true, holdsB: true,
			said: spoken{named(9, shaA, shaB), named(35, fix), said(40, ok, fix), named(41, newer), said(42, back, newer), named(43, other), said(44, ok, other)}},
		"a late ok on the fix, newer work was sent back before it": {record: elsewhere, holdsA: true, holdsB: true,
			said: spoken{named(9, shaA, shaB), named(35, fix), named(36, newer), said(40, back, newer), said(41, ok, fix), named(43, other), said(44, ok, other)}},
		"a fix was sent back, and its own fix accepted": {record: elsewhere,
			said: spoken{named(9, shaA, shaB), named(35, fix), said(40, back, fix), named(41, fix, newer), said(42, ok, newer), named(43, other), said(44, ok, other)}},
		"another repo was sent back and accepted": {record: elsewhere,
			said: spoken{named(9, shaA, shaB), named(35, fix, other), said(40, ok, fix), said(41, back, other), said(42, ok, other)}},
		"the fix was sent back, ok on another repo": {record: elsewhere, holdsA: true, holdsB: true,
			said: spoken{named(9, shaA, shaB), named(35, fix), said(40, ok, fix), said(41, back, fix), named(42, other), said(43, ok, other)}},
	} {
		t.Run(name, func(t *testing.T) {
			for sha, holds := range map[string]bool{shaA: tc.holdsA, shaB: tc.holdsB} {
				r, ended := rec(sha, StateFailed), at(30)
				r.CreatedAt, r.EndedAt = at(10), &ended
				g, _ := gateOf(&world{record: tc.record, noted: taskmodel.ReportedCommits(tc.said)}, r)
				g.Said = tc.said
				why, err := g.HoldsClose(t.Context(), demoTask())
				require.NoError(t, err)
				assert.Equal(t, holds, why != "", "%s: %s", sha[:4], why)
			}
		})
	}
}

// Only a commit whose review by Codex is waited for and got no reviewer may be read by
// Codex after the ok of another model.
func TestLacksCodex(t *testing.T) {
	head := &deliverymodel.Delivery{TaskKey: "DEMO-1", PRs: []deliverymodel.PR{{Repo: "acme/shop", Number: 7, State: deliverymodel.PROpen, Branch: "hero/DEMO-1", HeadSHA: shaA}}}
	for name, tc := range map[string]struct {
		change func(*Record)
		want   bool
	}{
		"failed":                               {func(*Record) {}, true},
		"expired":                              {func(r *Record) { r.State = StateExpired }, true},
		"holds only the merge":                 {func(r *Record) { r.Holds = tasktier.HoldsMerge }, true},
		"still asked for":                      {func(r *Record) { r.State = StateRequested }, false},
		"Codex said back":                      {func(r *Record) { r.State = StateBack }, false},
		"Codex said ok":                        {func(r *Record) { r.State = StateOK }, false},
		"advice":                               {func(r *Record) { r.Holds = tasktier.HoldsNone }, false},
		"replaced":                             {func(r *Record) { r.Stale, r.Repo = true, "acme/gone" }, false},
		"any model answers it":                 {func(r *Record) { r.AnyModel = true }, false},
		"a check":                              {func(r *Record) { r.Review = tasktier.ReviewCheck }, false},
		"another commit":                       {func(r *Record) { r.SHA = shaB }, false},
		"the head again":                       {func(r *Record) { r.Stale, r.Repo = true, "acme/Shop" }, true},
		"the head again, holds only the close": {func(r *Record) { r.Stale, r.Repo, r.Holds = true, "acme/shop", tasktier.HoldsClose }, false},
		"the head again, but of another repo":  {func(r *Record) { r.Stale, r.Repo = true, "acme/other" }, false},
		"the head again, Codex said back":      {func(r *Record) { r.Stale, r.Repo, r.State = true, "acme/shop", StateBack }, false},
	} {
		t.Run(name, func(t *testing.T) {
			r := rec(shaA, StateFailed)
			r.Review, r.Holds = tasktier.ReviewCodex, tasktier.HoldsBoth
			ended := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
			r.EndedAt = &ended
			tc.change(&r)
			at, lacks := LacksCodex([]Record{r}, head, shaA)
			assert.Equal(t, tc.want, lacks)
			assert.Equal(t, tc.want, at.Equal(ended))
		})
	}
	r := rec(shaA, StateFailed)
	r.Review, r.Stale = tasktier.ReviewCodex, true
	_, lacks := LacksCodex([]Record{r}, nil, shaA)
	assert.False(t, lacks, "no delivery record")
}
