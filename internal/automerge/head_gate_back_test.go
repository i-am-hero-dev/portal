package automerge

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
)

// The back of an earlier head is no verdict on the new one.
func TestHeadGate_AnEarlierBack(t *testing.T) {
	asked := reaction.Record{Repo: "alice/portal", SHA: sha1, Review: tasktier.ReviewCheck, Holds: tasktier.HoldsBoth, State: reaction.StateRequested}
	for name, tc := range map[string]struct {
		onHead  string // the verdict on the new head, "" = none yet
		records []reaction.Record
		want    Action
		why     string
	}{
		"its review runs":       {"", []reaction.Record{asked}, ActionWait, "the check review of " + sha1[:8]},
		"the head is sent back": {taskmodel.ReviewBack, nil, ActionBlock, "sent it back"},
	} {
		t.Run(name, func(t *testing.T) {
			w, said := newWorld(t, taskmodel.StatusReview), newVerdicts(t, "")
			said.add(taskmodel.ReviewBack, sha2, codexSession, actor.TypeAgent)
			if tc.onHead != "" {
				said.add(tc.onHead, sha1, codexSession, actor.TypeAgent)
			}
			w.act.Reviews = headGate(t, said, tc.records, w.tasks.task.ID)
			got := w.run(t)
			assert.Equal(t, tc.want, got.Action, got.Reason)
			assert.Contains(t, got.Reason, tc.why)
			assert.Equal(t, tc.want == ActionBlock, len(w.tasks.comments) > 0, "a wait is not said on the task")
		})
	}
}

// The whole way: the head waits for its review, and its ok starts the checks.
func TestHeadGate_AnEarlierBackThenTheOKStartsTheChecks(t *testing.T) {
	w, said := labelWorld(t), newVerdicts(t, "")
	said.add(taskmodel.ReviewBack, sha2, codexSession, actor.TypeAgent)
	w.act.Reviews = headGate(t, said, nil, w.tasks.task.ID)
	assert.Equal(t, ActionWait, w.run(t).Action)
	assert.Empty(t, w.tasks.comments)
	assert.Empty(t, w.recs.rec.AutoMerges)
	said.add(taskmodel.ReviewOK, sha1, codexSession, actor.TypeAgent)
	w.run(t)
	assert.Equal(t, []string{sha1}, w.gh.repo.labelled)
}
