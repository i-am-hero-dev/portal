package release_test

import (
	"testing"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// A commit under two merged pull requests takes an ok on both heads, also when no other
// task has said anything and the commit has an ok of its own.
func TestBorrowed_LocalMergedEnds(t *testing.T) {
	b, h1, h2 := hash("b"), hash("c"), hash("d")
	second := mergedPR(h2, b, h2)
	second.Number = 2
	for name, late := range map[string]bool{"reported": false, "pushed late": true} {
		t.Run(name, func(t *testing.T) {
			rec := deliverymodel.Delivery{PRs: []deliverymodel.PR{mergedPR(h1, b, h1), second}}
			if late {
				rec.Commits = []deliverymodel.Commit{commit(shop, "b")}
			}
			w := &borrowedWork{rec: rec, reported: []string{b}, handed: 2, mine: []*taskmodel.Comment{ok(taskT, 3, b)}}
			holds(t, w, b)

			w.mine = []*taskmodel.Comment{ok(taskT, 3, h1)}
			holds(t, w, b)

			w.mine = []*taskmodel.Comment{ok(taskT, 3, h1), ok(taskT, 4, h2)}
			passes(t, w, b)
		})
	}
}
