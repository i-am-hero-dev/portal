package automerge

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
)

// The head is not merged over what one reviewer found because another one said ok.
func TestHeadGate_AnotherReviewersBack(t *testing.T) {
	const ok, back = taskmodel.ReviewOK, taskmodel.ReviewBack
	const third = "tok#4712"
	for name, tc := range map[string]struct {
		said func(v *verdictList)
		want Action
	}{
		"back, then ok of another": {func(v *verdictList) {
			v.add(back, sha1, third, actor.TypeAgent)
			v.add(ok, sha1, codexSession, actor.TypeAgent)
		}, ActionBlock},
		"back, then ok of the same": {func(v *verdictList) {
			v.add(back, sha1, codexSession, actor.TypeAgent)
			v.add(ok, sha1, codexSession, actor.TypeAgent)
		}, ActionMerge},
		"back of a hosted run, then ok of one": {func(v *verdictList) {
			v.add(back, sha1, "reviewer", actor.TypeSystem)
			v.add(ok, sha1, "reviewer", actor.TypeSystem)
		}, ActionBlock},
		"back, then ok of a person": {func(v *verdictList) {
			v.add(back, sha1, third, actor.TypeAgent)
			v.add(ok, sha1, "alice", actor.TypeUser)
		}, ActionMerge},
		"back on the head before, ok on this one": {func(v *verdictList) {
			v.add(back, sha2, third, actor.TypeAgent)
			v.add(ok, sha1, codexSession, actor.TypeAgent)
		}, ActionMerge},
		"back, ok of another, then of the author's model by the same": {func(v *verdictList) {
			v.add(back, sha1, claudeSession, actor.TypeAgent)
			v.add(ok, sha1, codexSession, actor.TypeAgent)
			v.add(ok, sha1, claudeSession, actor.TypeAgent)
		}, ActionMerge},
		"two oks": {func(v *verdictList) {
			v.add(ok, sha1, third, actor.TypeAgent)
			v.add(ok, sha1, codexSession, actor.TypeAgent)
		}, ActionMerge},
	} {
		t.Run(name, func(t *testing.T) {
			w, said := newWorld(t, taskmodel.StatusReview), newVerdicts(t, claudeSession)
			tc.said(said)
			w.act.Reviews = headGate(t, said, nil, w.tasks.task.ID)
			got := w.run(t)
			assert.Equal(t, tc.want, got.Action, got.Reason)
			assert.Equal(t, tc.want == ActionMerge, len(w.gh.repo.merges) == 1)
			if tc.want == ActionBlock {
				assert.Contains(t, got.Reason, "sent this commit back")
			}
		})
	}
}

// A hosted run stores its back before its comment: nothing is merged over it before the
// comment, on a retry, and after it; also when the ok is older than the back.
func TestHeadGate_ASavedBack(t *testing.T) {
	hour := func(h int) time.Time { return time.Date(2026, 12, 1, h, 0, 0, 0, time.UTC) }
	for name, tc := range map[string]struct {
		at   time.Time
		says string
	}{"an ok after the back": {hour(8), "a hosted run"}, "an ok before the back": {hour(10), "sent it back"}} {
		at := tc.at
		w, said := newWorld(t, taskmodel.StatusReview), newVerdicts(t, "")
		said.add(taskmodel.ReviewOK, sha1, codexSession, actor.TypeAgent)
		run := bson.NewObjectID()
		saved := reaction.Record{
			TaskID: w.tasks.task.ID, Repo: "alice/portal", SHA: sha1, State: reaction.StateBack, Holds: tasktier.HoldsNone, EndedAt: &at,
			Attempts: []reaction.Attempt{{RunID: run}},
			Verdict:  &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: sha1, DecidedAt: at},
		}
		gate := headGate(t, said, []reaction.Record{saved}, w.tasks.task.ID)
		held := func(when string) {
			ok, err := gate.Approved(t.Context(), w.tasks.task, "alice/portal", sha1)
			require.NoError(t, err)
			assert.False(t, ok, "%s, %s", name, when)
			hold, err := gate.MergeHold(t.Context(), w.tasks.task, "alice/portal", sha1, false)
			require.NoError(t, err)
			assert.Contains(t, hold.Why, tc.says, "%s, %s", name, when)
		}
		held("saved")
		held("saved, asked again")
		c := said.add(taskmodel.ReviewBack, sha1, "reviewer", actor.TypeSystem)
		c.ID, c.CreatedAt = run, at
		held("published")
		w.act.Reviews = gate
		got := w.run(t)
		assert.Equal(t, ActionBlock, got.Action, got.Reason)
		assert.Empty(t, w.gh.repo.merges)
	}
}

// Two reviewers sent the head back: a repeat review of a third one answers neither, and
// the back of the one stands when the other took theirs away.
func TestHeadGate_TwoBacksAndARepeatReview(t *testing.T) {
	for name, takes := range map[string]bool{"the third one says ok": false, "one takes theirs away too": true} {
		w, said := newWorld(t, taskmodel.StatusReview), newVerdicts(t, "")
		said.add(taskmodel.ReviewBack, sha1, "tok#codex-1", actor.TypeAgent)
		said.add(taskmodel.ReviewBack, sha1, "tok#codex-3", actor.TypeAgent)
		again := said.add(taskmodel.ReviewOK, sha1, codexSession, actor.TypeAgent)
		again.Review.Again, again.Review.StartedAt = "settled", again.CreatedAt.Add(-time.Second)
		if takes {
			said.add(taskmodel.ReviewOK, sha1, "tok#codex-3", actor.TypeAgent)
		}
		w.act.Reviews = headGate(t, said, nil, w.tasks.task.ID)
		got := w.run(t)
		assert.Equal(t, ActionBlock, got.Action, name)
		assert.Contains(t, got.Reason, "sent this commit back", name)
		assert.Empty(t, w.gh.repo.merges, name)
	}
}
