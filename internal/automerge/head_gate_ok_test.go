package automerge

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// HeadOK says whether the head itself has an ok that stands; the card shows the review of
// the head as passed only then.
func TestHeadGate_SaysWhetherTheHeadHasItsOK(t *testing.T) {
	const ok, back = taskmodel.ReviewOK, taskmodel.ReviewBack
	for name, tc := range map[string]struct {
		said func(v *verdictList)
		want bool
	}{
		"no review":           {func(*verdictList) {}, false},
		"ok":                  {func(v *verdictList) { v.add(ok, sha1, codexSession, actor.TypeAgent) }, true},
		"ok on an older head": {func(v *verdictList) { v.add(ok, sha2, codexSession, actor.TypeAgent) }, false},
		"back after the ok": {func(v *verdictList) {
			v.add(ok, sha1, codexSession, actor.TypeAgent)
			v.add(back, sha1, claudeSession, actor.TypeAgent)
		}, false},
		"back without commit": {func(v *verdictList) {
			v.add(ok, sha1, codexSession, actor.TypeAgent)
			v.add(back, "", claudeSession, actor.TypeAgent)
		}, false},
		"only the author's ok": {func(v *verdictList) { v.add(ok, sha1, claudeSession, actor.TypeAgent) }, false},
	} {
		t.Run(name, func(t *testing.T) {
			w, said := newWorld(t, taskmodel.StatusReview), newVerdicts(t, claudeSession)
			tc.said(said)
			h, err := headGate(t, said, nil, w.tasks.task.ID).MergeHold(context.Background(), w.tasks.task, "alice/portal", sha1, false)
			require.NoError(t, err)
			assert.Equal(t, tc.want, h.HeadOK, h.Why)
		})
	}
}
