package reaction

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/tasktier"
)

// With the machine that hosts Codex gone, the one review is a Claude run.
func TestAPushedFixWithoutCodex(t *testing.T) {
	w := newPushedWorld(t)
	w.codex = false
	w.onMain(shaB, "fix: rounding (DEMO-1)")
	w.look(mainPush(shaB))
	assert.Equal(t, []string{tasktier.ReviewCheck + " " + shaB}, w.launched)
}

// Contains: the commits of a repo are one line in the order of the list, whatever
// their times say.
func (f finder) Contains(_ context.Context, _, repo, head, sha string) (bool, error) {
	at := func(sha string) int {
		return slices.IndexFunc(f.w.commits[repo], func(c Commit) bool { return c.SHA == sha })
	}
	if head == sha {
		return true, nil
	}
	if head == "" && f.w.offMain {
		return false, nil
	}
	if err := f.w.lost[sha]; err != nil {
		return false, err
	}
	if slices.Contains(f.w.gone, sha) || slices.Contains(f.w.gone, head) || slices.Contains(f.w.apart, sha) || slices.Contains(f.w.apart, head) {
		return false, nil
	}
	return at(sha) >= 0 && (head == "" || at(sha) < at(head)), nil
}
