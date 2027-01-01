package automerge

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
)

// A tier asks Codex for a review and nobody could give it. Codex says ok later, and
// then another model does too: the newest ok is not the one that answers the review.
func TestHeadGate_AnOKOfCodexBeforeTheOneOfAnotherModel(t *testing.T) {
	const ok, back = taskmodel.ReviewOK, taskmodel.ReviewBack
	const third = "tok#4712" // a session of a model that is neither Codex nor the author's
	before, after := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC), time.Date(2026, 12, 1, 9, 0, 30, 0, time.UTC)
	for name, tc := range map[string]struct {
		codexOn string // the commit that Codex says ok to, first
		between func(v *verdictList)
		ended   time.Time // the review of the tier
		author  string    // whose ok is no second opinion
		want    Action
	}{
		"nothing between":                {sha1, nil, before, "", ActionMerge},
		"back on the head between":       {sha1, func(v *verdictList) { v.add(back, sha1, third, actor.TypeAgent) }, before, "", ActionBlock},
		"back on another commit between": {sha1, func(v *verdictList) { v.add(back, sha2, third, actor.TypeAgent) }, before, "", ActionMerge},
		"back about no commit between":   {sha1, func(v *verdictList) { v.add(back, "", third, actor.TypeAgent) }, before, "", ActionBlock},
		"Codex took its ok back": {sha1, func(v *verdictList) {
			v.add(back, "", codexSession, actor.TypeAgent).Review.TakesBack = sha1
		}, before, "", ActionBlock},
		"late back of a review that was over": {sha1, func(v *verdictList) {
			v.add(back, "", third, actor.TypeAgent).Review.Late = true
		}, before, "", ActionMerge},
		"back of another, then Codex says ok again": {sha1, func(v *verdictList) {
			v.add(back, sha1, third, actor.TypeAgent)
			v.add(ok, sha1, codexSession, actor.TypeAgent)
		}, before, "", ActionBlock},
		"back of Codex, then Codex says ok again": {sha1, func(v *verdictList) {
			v.add(back, sha1, codexSession, actor.TypeAgent)
			v.add(ok, sha1, codexSession, actor.TypeAgent)
		}, before, "", ActionMerge},
		"the review ended after the ok of Codex": {sha1, nil, after, "", ActionBlock},
		"Codex read an earlier head":             {sha2, nil, before, "", ActionBlock},
		"Codex did the work":                     {sha1, nil, before, codexSession, ActionBlock},
	} {
		t.Run(name, func(t *testing.T) {
			w, said := newWorld(t, taskmodel.StatusReview), newVerdicts(t, tc.author)
			said.add(ok, tc.codexOn, codexSession, actor.TypeAgent)
			if tc.between != nil {
				tc.between(said)
			}
			said.add(ok, sha1, claudeSession, actor.TypeAgent)
			w.act.Reviews = headGate(t, said, []reaction.Record{{
				Repo: "alice/portal", SHA: sha1, Review: tasktier.ReviewCodex, Holds: tasktier.HoldsBoth, State: reaction.StateExpired, EndedAt: &tc.ended,
			}}, w.tasks.task.ID)
			got := w.run(t)
			assert.Equal(t, tc.want, got.Action, got.Reason)
			assert.Equal(t, tc.want == ActionMerge, len(w.gh.repo.merges) == 1)
		})
	}

	t.Run("a back after both", func(t *testing.T) {
		w, said := newWorld(t, taskmodel.StatusReview), newVerdicts(t, "")
		said.add(ok, sha1, codexSession, actor.TypeAgent)
		said.add(ok, sha1, claudeSession, actor.TypeAgent)
		said.add(back, sha1, third, actor.TypeAgent)
		w.act.Reviews = headGate(t, said, nil, w.tasks.task.ID)
		assert.Equal(t, ActionBlock, w.run(t).Action)
	})
}
