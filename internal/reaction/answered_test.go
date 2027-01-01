package reaction

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

type spoken []*taskmodel.Comment

func (s spoken) FindByTaskID(context.Context, bson.ObjectID) ([]*taskmodel.Comment, error) {
	return s, nil
}

// A review asked for by a setting that is off by now ended without an ok. Another
// review said ok since: the task closes.
func TestHoldsClose_TheOkOfAnotherReviewAnswers(t *testing.T) {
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
	codex, unknown := said(40, ok, shaA), said(40, ok, shaA)
	codex.AuthorID, unknown.Review.ReviewerUnknown = "t#codex-1", true
	other := deliverymodel.Commit{Repo: "acme/other", SHA: shaB}
	for name, tc := range map[string]struct {
		state  string
		review string
		said   spoken
		record *deliverymodel.Delivery
		holds  bool
	}{
		"nothing else was said":            {state: StateFailed, said: spoken{named(9, shaA)}, holds: true},
		"nobody, an ok before":             {state: StateFailed, said: spoken{named(9, shaA), said(15, ok, shaA)}},
		"nobody, an ok later":              {state: StateExpired, said: spoken{named(9, shaA), said(40, ok, shaA)}},
		"nobody, an ok on the next commit": {state: StateFailed, said: spoken{named(9, shaA), named(35, shaA, shaB), said(40, ok, shaB)}},
		"nobody, a back":                   {state: StateFailed, said: spoken{named(9, shaA), said(40, back, shaA)}, holds: true},
		"back, an ok on the fix":           {state: StateBack, said: spoken{named(9, shaA), said(15, ok, shaA), said(31, back, shaA), named(35, shaB, shaA), said(40, ok, shaB)}},
		"back, an ok before it":            {state: StateBack, said: spoken{named(9, shaA), said(15, ok, shaA)}, holds: true},
		"back, an ok on it since":          {state: StateBack, said: spoken{named(9, shaA), said(31, back, shaA), said(40, ok, shaA)}},
		"back, the fix has no ok yet":      {state: StateBack, said: spoken{named(9, shaA), said(31, back, shaA), said(32, ok, shaA), named(35, shaB)}, holds: true},
		"back, an ok on an older commit":   {state: StateBack, said: spoken{named(5, shaB), named(9, shaA), said(31, back, shaA), said(40, ok, shaB)}, holds: true},
		"back, an ok of nobody known":      {state: StateBack, said: spoken{named(9, shaA), said(31, back, shaA), unknown}, holds: true},
		"still asked for":                  {state: StateRequested, said: spoken{named(9, shaA), said(40, ok, shaA)}, holds: true},
		"Codex was asked, another said ok": {state: StateBack, review: tasktier.ReviewCodex, said: spoken{named(9, shaA), said(40, ok, shaA)}, holds: true},
		"Codex was asked and said ok":      {state: StateExpired, review: tasktier.ReviewCodex, said: spoken{named(9, shaA), codex}},
		"another review than for security": {state: StateFailed, review: tasktier.ReviewSecurity, said: spoken{named(9, shaA), said(40, ok, shaA)}, holds: true},
		"its pull request is still open": {state: StateBack, said: spoken{named(9, shaA), named(35, shaB), said(40, ok, shaB)}, holds: true,
			record: &deliverymodel.Delivery{PRs: []deliverymodel.PR{openPR(1, shaA)}}},
		"the ok is about another repo": {state: StateBack, said: spoken{named(9, shaA), named(35, shaB), said(40, ok, shaB)}, holds: true,
			record: &deliverymodel.Delivery{Commits: []deliverymodel.Commit{other}}},
	} {
		t.Run(name, func(t *testing.T) {
			r, ended := rec(shaA, tc.state), at(30)
			r.CreatedAt, r.EndedAt = at(10), &ended
			if tc.review != "" {
				r.Review = tc.review
			}
			g, _ := gateOf(&world{record: tc.record, noted: taskmodel.ReportedCommits(tc.said)}, r)
			g.Said = tc.said
			why, err := g.HoldsClose(t.Context(), demoTask())
			require.NoError(t, err)
			assert.Equal(t, tc.holds, why != "", why)
		})
	}
}

// The merge of a pull request looks at the ok on its head in the same way.
func TestMergeHold_AnOkBeforeAReviewThatNobodyGave(t *testing.T) {
	for state, holds := range map[string]bool{StateFailed: false, StateExpired: false, StateBack: true, StateRequested: true} {
		r, ended := rec(shaA, state), time.Date(2026, 1, 2, 3, 30, 0, 0, time.UTC)
		r.EndedAt = &ended
		g, _ := gateOf(&world{}, r)
		h, err := g.MergeHold(t.Context(), demoTask(), "acme/shop", shaA, &Accepted{At: ended.Add(-time.Minute)})
		require.NoError(t, err)
		assert.Equal(t, holds, h.Why != "", state)
	}
}
