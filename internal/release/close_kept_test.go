package release_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// The task handed a member of its merged head over again: an ok of that head given since
// counts, also beside the task's own older one.
func TestBorrowed_AFreshHeadAfterARepeatHandOver(t *testing.T) {
	b, h := hash("b"), hash("c")
	pr := mergedPR(h, b, h)
	w := &borrowedWork{
		rec:      deliverymodel.Delivery{PRs: []deliverymodel.PR{pr}},
		holders:  []deliverymodel.Delivery{holder(taskF, pr)},
		mine:     []*taskmodel.Comment{ok(taskT, 1, h)},
		reported: []string{b}, handed: 2,
	}
	assert.NotEmpty(t, w.closing(t), "the ok is older than the hand-over")
	w.theirs = []*taskmodel.Comment{ok(taskF, 3, h)}
	assert.Empty(t, w.closing(t))
}

// A need that the task's own verdicts meet stays met when another one is borrowed, although
// the others' verdicts have a back on it.
func TestBorrowed_LocalApprovalsSurviveBorrowing(t *testing.T) {
	b, c, h1, h2 := hash("b"), hash("e"), hash("c"), hash("d")
	first, second := mergedPR(h1, b, h1), mergedPR(h2, b, h2)
	second.Number = 2
	for name, tc := range map[string]struct {
		mine, theirs []*taskmodel.Comment
		reported     []string
	}{
		"borrowed for another commit": {
			mine:     []*taskmodel.Comment{ok(taskT, 3, b), ok(taskT, 4, h1), ok(taskT, 5, h2)},
			theirs:   []*taskmodel.Comment{back(taskF, 6, b), ok(taskG, 7, c)},
			reported: []string{b, c},
		},
		"borrowed for the other head": {
			mine:     []*taskmodel.Comment{ok(taskT, 3, h1)},
			theirs:   []*taskmodel.Comment{back(taskF, 4, h1), ok(taskG, 5, h2)},
			reported: []string{b},
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := &borrowedWork{
				rec:      deliverymodel.Delivery{PRs: []deliverymodel.PR{first, second}, Commits: []deliverymodel.Commit{commit(shop, "b")}},
				holders:  []deliverymodel.Delivery{holder(taskF, first, second), {TaskID: taskG, Commits: []deliverymodel.Commit{commit(app, "e")}}},
				mine:     tc.mine,
				theirs:   tc.theirs,
				reported: tc.reported, handed: 2,
			}
			assert.Empty(t, w.closing(t))
		})
	}
}
