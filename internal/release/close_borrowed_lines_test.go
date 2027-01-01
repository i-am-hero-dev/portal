package release_test

import (
	"testing"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// An ok has to name a commit: one that names none, or too little of one, approves nothing.
func TestBorrowed_AnOkWithoutACommit(t *testing.T) {
	b := hash("b")
	for _, named := range []string{"", b[:6]} {
		holds(t, &borrowedWork{
			holders: []deliverymodel.Delivery{{TaskID: taskF, Commits: []deliverymodel.Commit{commit(shop, "b")}}},
			mine:    []*taskmodel.Comment{ok(taskT, 1, hash("a"))}, reported: []string{b}, handed: 2,
			theirs: []*taskmodel.Comment{ok(taskF, 3, named)},
		}, b)
	}
}

// The merge commit on record is a line of its own: it does not stand for the unread list.
func TestBorrowed_ARecordedMergeLeavesThePullRequestUnread(t *testing.T) {
	b, u, m := hash("b"), hash("c"), hash("d")
	unread := mergedPR(u)
	unread.MergeSHA = m
	w := &borrowedWork{
		rec:     deliverymodel.Delivery{Commits: []deliverymodel.Commit{commit(shop, "b"), commit(shop, "d")}, PRs: []deliverymodel.PR{unread}},
		holders: []deliverymodel.Delivery{{TaskID: taskF, Commits: []deliverymodel.Commit{commit(shop, "b")}}},
		mine:    []*taskmodel.Comment{ok(taskT, 1, hash("a"))},
		theirs:  []*taskmodel.Comment{ok(taskF, 3, b)},
	}
	holds(t, w, b)
}

// The second pull request starts where the first one merged: one head's ok is not both.
func TestBorrowed_StackedPullRequestsStayApart(t *testing.T) {
	b, h1, m1, m2 := hash("b"), hash("c"), hash("d"), hash("e")
	first, second := mergedPR(h1, h1), mergedPR(m1, b, m1)
	first.MergeSHA, second.Number, second.MergeSHA = m1, 2, m2
	holds(t, &borrowedWork{
		rec:     deliverymodel.Delivery{PRs: []deliverymodel.PR{first, second}},
		holders: []deliverymodel.Delivery{holder(taskF, first, second)},
		mine:    []*taskmodel.Comment{ok(taskT, 1, hash("a"))}, reported: []string{b}, handed: 2,
		theirs: []*taskmodel.Comment{ok(taskF, 3, h1)},
	}, b)
}

func TestBorrowed_AnOkOnTheLandedCommit(t *testing.T) {
	h, l := hash("c"), hash("d")
	landed := mergedPR(h, h)
	landed.LandedSHA, landed.Base = l, "feature"
	passes(t, &borrowedWork{
		rec:  deliverymodel.Delivery{Commits: []deliverymodel.Commit{commit(shop, "d")}, PRs: []deliverymodel.PR{landed}},
		mine: []*taskmodel.Comment{ok(taskT, 1, l)},
	}, l)
}

// A short hash of two commits names neither.
func TestBorrowed_AReportedHashOfTwoCommits(t *testing.T) {
	b, twin := hash("b"), hash("b")[:12]+hash("e")[:28]
	other := deliverymodel.Commit{Repo: app, SHA: twin}
	holds(t, &borrowedWork{
		holders: []deliverymodel.Delivery{
			{TaskID: taskF, Commits: []deliverymodel.Commit{commit(shop, "b")}}, {TaskID: taskG, Commits: []deliverymodel.Commit{other}},
		},
		mine: []*taskmodel.Comment{ok(taskT, 1, hash("a"))}, reported: []string{b[:12]}, handed: 2,
		theirs: []*taskmodel.Comment{ok(taskG, 3, twin)},
	}, b[:12])
}

// GitHub has not told the merge commit: the head still speaks for what is under it.
func TestBorrowed_AMergeWithoutItsCommit(t *testing.T) {
	x, h := hash("b"), hash("c")
	w := &borrowedWork{
		rec:     deliverymodel.Delivery{PRs: []deliverymodel.PR{mergedPR(h, x, h)}},
		holders: []deliverymodel.Delivery{holder(taskF, mergedPR(h, x, h))},
		mine:    []*taskmodel.Comment{ok(taskT, 1, hash("a"))}, reported: []string{x}, handed: 2,
		theirs: []*taskmodel.Comment{ok(taskF, 3, h)},
	}
	passes(t, w, x)
}
