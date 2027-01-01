package release_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// passes asserts that both gates accept the commit, holds that both refuse it.
func passes(t *testing.T, w *borrowedWork, sha string) {
	t.Helper()
	assert.Empty(t, w.closing(t), "closing")
	assert.True(t, w.reviewed(t, sha), "review of %s", sha[:8])
}

func holds(t *testing.T, w *borrowedWork, sha string) {
	t.Helper()
	assert.NotEmpty(t, w.closing(t), "closing")
	assert.False(t, w.reviewed(t, sha), "review of %s", sha[:8])
}

func TestBorrowed_ReplacementAndUnreadLines(t *testing.T) {
	b, h, u := hash("b"), hash("c"), hash("d")
	replaced := mergedPR(h, h)
	replaced.OldHeads = []string{b}
	w := &borrowedWork{
		rec:     deliverymodel.Delivery{PRs: []deliverymodel.PR{replaced, mergedPR(u)}},
		holders: []deliverymodel.Delivery{holder(taskF, mergedPR(h, h))},
		mine:    []*taskmodel.Comment{ok(taskT, 1, hash("a"))}, reported: []string{b}, handed: 2,
		theirs: []*taskmodel.Comment{ok(taskF, 3, h)},
	}
	holds(t, w, b)
	w.theirs = append(w.theirs, ok(taskF, 4, u))
	passes(t, w, b)
}

func TestBorrowed_ShortCommits(t *testing.T) {
	b, twin := hash("b"), hash("b")[:12]+hash("e")[:28]
	w := &borrowedWork{
		holders: []deliverymodel.Delivery{{TaskID: taskF, Commits: []deliverymodel.Commit{commit(shop, "b")}}},
		mine:    []*taskmodel.Comment{ok(taskT, 1, hash("a"))}, reported: []string{b[:12]}, handed: 2,
		theirs: []*taskmodel.Comment{ok(taskF, 3, b)},
	}
	passes(t, w, b[:12])

	w.holders[0].Commits = append(w.holders[0].Commits, deliverymodel.Commit{Repo: shop, SHA: twin})
	w.theirs = []*taskmodel.Comment{ok(taskF, 3, b[:12])}
	holds(t, w, b[:12])
}

func TestBorrowed_TheAuthorsOwnOk(t *testing.T) {
	b := hash("b")
	left := ok(taskF, 3, b)
	left.Review.NoSecondOpinion = true
	holds(t, &borrowedWork{
		holders: []deliverymodel.Delivery{{TaskID: taskF, Commits: []deliverymodel.Commit{commit(shop, "b")}}},
		mine:    []*taskmodel.Comment{ok(taskT, 1, hash("a"))}, reported: []string{b}, handed: 2,
		theirs: []*taskmodel.Comment{left},
	}, b)
}

func TestBorrowed_ABackElsewhereStaysWithItsWork(t *testing.T) {
	b, c := hash("b"), hash("c")
	for name, sentBack := range map[string]*taskmodel.Comment{"withdrawn": withdrawal(taskF, 5, b), "unnamed": back(taskF, 5, "")} {
		t.Run(name, func(t *testing.T) {
			w := &borrowedWork{
				rec: deliverymodel.Delivery{Commits: []deliverymodel.Commit{commit(shop, "b"), commit(app, "c")}},
				holders: []deliverymodel.Delivery{
					{TaskID: taskF, Commits: []deliverymodel.Commit{commit(shop, "b")}},
					{TaskID: taskG, Commits: []deliverymodel.Commit{commit(app, "c")}},
				},
				mine:   []*taskmodel.Comment{ok(taskT, 1, hash("a"))},
				theirs: []*taskmodel.Comment{ok(taskF, 3, b), ok(taskG, 4, c), sentBack, ok(taskF, 6, b)},
			}
			passes(t, w, b)
			passes(t, w, c)
		})
	}
}

func TestBorrowed_AFreshOkBesideAnOldOne(t *testing.T) {
	b := hash("b")
	passes(t, &borrowedWork{
		holders: []deliverymodel.Delivery{{TaskID: taskF, Commits: []deliverymodel.Commit{commit(shop, "b")}}},
		mine:    []*taskmodel.Comment{ok(taskT, 1, b)}, reported: []string{b}, handed: 5,
		theirs: []*taskmodel.Comment{ok(taskF, 6, b)},
	}, b)
}

func TestBorrowed_SplitAndIndirectMergeEvidence(t *testing.T) {
	b, h, m := hash("b"), hash("c"), hash("d")
	squash, landed := mergedPR(h), mergedPR(h)
	squash.MergeSHA, landed.LandedSHA, landed.Base = m, m, "feature"
	for name, own := range map[string]deliverymodel.PR{"squash": squash, "indirect": landed} {
		t.Run(name, func(t *testing.T) {
			w := &borrowedWork{
				rec:     deliverymodel.Delivery{Commits: []deliverymodel.Commit{commit(shop, "d")}, PRs: []deliverymodel.PR{own}},
				holders: []deliverymodel.Delivery{holder(taskF, mergedPR(h, b, h))},
				mine:    []*taskmodel.Comment{ok(taskT, 1, hash("a"))},
				theirs:  []*taskmodel.Comment{ok(taskF, 3, h), back(taskF, 4, b)},
			}
			holds(t, w, m)
			w.theirs = append(w.theirs, ok(taskF, 5, h))
			passes(t, w, m)
		})
	}
}

func TestBorrowed_EveryMergedEndIsNeeded(t *testing.T) {
	b, h1, h2 := hash("b"), hash("c"), hash("d")
	prs := []deliverymodel.PR{mergedPR(h1, b, h1), mergedPR(h2, b, h2)}
	for name, tc := range map[string]struct {
		approved []string
		passes   bool
	}{"only the commit": {approved: []string{b}}, "one head": {approved: []string{h1}}, "both heads": {approved: []string{h1, h2}, passes: true}} {
		t.Run(name, func(t *testing.T) {
			w := &borrowedWork{
				rec:     deliverymodel.Delivery{PRs: prs},
				holders: []deliverymodel.Delivery{holder(taskF, prs...)},
				mine:    []*taskmodel.Comment{ok(taskT, 1, hash("a"))}, reported: []string{b}, handed: 2,
			}
			for _, sha := range tc.approved {
				w.theirs = append(w.theirs, ok(taskF, 3, sha))
			}
			assert.Equal(t, tc.passes, w.ended(t, b, 2), "the check that ended")
			if tc.passes {
				passes(t, w, b)
				return
			}
			holds(t, w, b)
		})
	}
}

func TestBorrowed_AWithdrawalNamesItsCommit(t *testing.T) {
	a, b := hash("a"), hash("b")
	passes(t, &borrowedWork{
		rec:     deliverymodel.Delivery{Commits: []deliverymodel.Commit{commit(app, "a"), commit(shop, "b")}},
		holders: []deliverymodel.Delivery{{TaskID: taskF, Commits: []deliverymodel.Commit{commit(app, "a"), commit(shop, "b")}}},
		mine:    []*taskmodel.Comment{ok(taskT, 1, a)},
		theirs:  []*taskmodel.Comment{ok(taskF, 3, b), withdrawal(taskF, 4, a)},
	}, b)
}

func TestBorrowed_AResolvedBackStaysResolved(t *testing.T) {
	a, b := hash("a"), hash("b")
	w := &borrowedWork{
		rec: deliverymodel.Delivery{Commits: []deliverymodel.Commit{commit(shop, "a"), commit(app, "b")}},
		holders: []deliverymodel.Delivery{
			{TaskID: taskF, Commits: []deliverymodel.Commit{commit(shop, "a")}},
			{TaskID: taskG, Commits: []deliverymodel.Commit{commit(app, "b")}},
		},
		mine:   []*taskmodel.Comment{back(taskT, 1, a), ok(taskT, 2, a)},
		theirs: []*taskmodel.Comment{back(taskF, 3, a), ok(taskG, 4, b)},
	}
	passes(t, w, a)
	passes(t, w, b)
}

// The third task holds only the work that the pull request was made for.
func TestBorrowed_ABackOnTheWork(t *testing.T) {
	b, h, m := hash("b"), hash("c"), hash("d")
	own := mergedPR(h)
	own.MergeSHA, own.Work = m, b
	for name, sentBack := range map[string]*taskmodel.Comment{
		"later": back(taskG, 4, b), "the same moment": back(taskG, 3, b), "withdrawn": withdrawal(taskG, 4, b),
	} {
		t.Run(name, func(t *testing.T) {
			w := &borrowedWork{
				rec: deliverymodel.Delivery{Commits: []deliverymodel.Commit{commit(shop, "d")}, PRs: []deliverymodel.PR{own}},
				holders: []deliverymodel.Delivery{
					holder(taskF, mergedPR(h)),
					{TaskID: taskG, Commits: []deliverymodel.Commit{commit(shop, "b")}},
				},
				mine:   []*taskmodel.Comment{ok(taskT, 1, hash("a"))},
				theirs: []*taskmodel.Comment{ok(taskF, 3, h), sentBack},
			}
			holds(t, w, m)
			assert.False(t, w.reviewed(t, h), "the head")
			assert.False(t, w.ended(t, h, 2), "the failed check of the head")
			w.theirs = append(w.theirs, ok(taskF, 5, h))
			passes(t, w, m)
		})
	}
}

func TestBorrowed_TheRequiredEndsSurviveTheFilter(t *testing.T) {
	a, b, h, u := hash("a"), hash("b"), hash("c"), hash("d")
	replacedB, replacedA := mergedPR(h, h), mergedPR(h, h)
	replacedB.OldHeads, replacedA.OldHeads = []string{b}, []string{a}
	inApp := deliverymodel.Delivery{TaskID: taskG, Commits: []deliverymodel.Commit{commit(app, "b")}}
	for name, w := range map[string]*borrowedWork{
		"replaced": {
			rec:     deliverymodel.Delivery{PRs: []deliverymodel.PR{replacedB}},
			holders: []deliverymodel.Delivery{holder(taskF, mergedPR(h, h))},
			theirs:  []*taskmodel.Comment{ok(taskF, 3, h)},
		},
		"unread merge": {
			rec: deliverymodel.Delivery{Commits: []deliverymodel.Commit{commit(shop, "b")}, PRs: []deliverymodel.PR{mergedPR(u)}},
			holders: []deliverymodel.Delivery{
				holder(taskF, mergedPR(u)), {TaskID: taskF, Commits: []deliverymodel.Commit{commit(shop, "b")}},
			},
			theirs: []*taskmodel.Comment{ok(taskF, 3, b), ok(taskF, 3, u)},
		},
		"replaced after a back": {
			rec:     deliverymodel.Delivery{Commits: []deliverymodel.Commit{commit(app, "b")}, PRs: []deliverymodel.PR{replacedA}},
			holders: []deliverymodel.Delivery{holder(taskF, mergedPR(h, h)), inApp},
			mine:    []*taskmodel.Comment{back(taskT, 1, a)},
			theirs:  []*taskmodel.Comment{ok(taskF, 3, h), ok(taskG, 4, b)},
		},
	} {
		t.Run(name, func(t *testing.T) { assert.True(t, w.reviewed(t, b)) })
	}
}
