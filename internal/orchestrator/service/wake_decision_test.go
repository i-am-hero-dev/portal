package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// A decision that waits for the other model: every line of the task says who has to
// answer, none says that it waits for a review.
func TestWake_ADecisionGoesToTheOtherModel(t *testing.T) {
	s := newWakes(t)
	s.set.Reviewers = []string{"codex-rev"}
	const review, progress = taskmodel.StatusReview, taskmodel.StatusInProgress
	codex := &model.Undecided{CommentID: "c1", By: "Claude", Waits: "Codex"}
	told := func(events ...model.Event) string {
		before := len(s.texts)
		for i := range events {
			events[i].TaskKey = "DEMO-2"
		}
		s.happen(events...)
		s.next()
		require.Len(t, s.texts, before+1)
		s.end(true)
		return s.woke()
	}
	why := told(
		model.Event{Kind: model.EventPosition, Status: review, Undecided: codex},
		model.Event{Kind: model.EventReviewer, SessionID: "codex-rev", Status: review, Undecided: codex},
	)
	assert.Contains(t, why, "DEMO-2 has a decision of Claude in comment c1 that waits for an answer of Codex: ask for it in this run, and start no review of DEMO-2 before the answer")
	assert.Contains(t, why, "session codex-rev, which reviews, is free, and a decision on DEMO-2 waits for an answer of Codex")
	assert.NotContains(t, why, "DEMO-2 waits for a review")
	assert.Equal(t, []string{"codex-rev"}, s.betweenFor.Reviewers)
	assert.Equal(t, []string{"s1", "codex-rev"}, s.betweenFor.Sessions, "the events of the reviewers are read too")

	why = told(model.Event{Kind: model.EventReview, Status: review, Undecided: codex})
	assert.Contains(t, why, "DEMO-2 was handed over for review (now review), but its decision in comment c1 comes first: it waits for an answer of Codex")

	why = told(model.Event{Kind: model.EventPosition, Status: review})
	assert.Contains(t, why, "DEMO-2 has an answer to a decision in its comments: settle it as the rules say (now review)")
	assert.NotContains(t, why, "waits for an answer")

	why = told(model.Event{Kind: model.EventPosition, Status: review, Undecided: &model.Undecided{CommentID: "c2", By: "Codex", Waits: "Claude"}})
	assert.Contains(t, why, "a decision of Codex in comment c2 that waits for an answer of Claude")

	why = told(model.Event{Kind: model.EventBack, Status: progress})
	assert.Contains(t, why, "DEMO-2 came back from review")
	assert.NotContains(t, why, "waits for an answer")
}
