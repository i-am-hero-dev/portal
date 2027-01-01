package service

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
)

// The list of what nobody has says which of them cannot be handed out yet.
func TestNobodyHas_SaysWhichTextWaits(t *testing.T) {
	assert.Equal(t, "DEMO-2 low (needs its text read: start_review kind task); DEMO-3 low; DEMO-4 low (its text is being read)",
		nobodyHas("DEMO", &orchestrator.Moves{NobodyRead: true, Nobody: []orchestrator.Unassigned{
			{TaskKey: "DEMO-2", Priority: "low", Reading: model.TextUnread},
			{TaskKey: "DEMO-3", Priority: "low"},
			{TaskKey: "DEMO-4", Priority: "low", Reading: model.TextBeingRead},
		}}))
}

// A decision comes first, and the line still says what the text waits for after it.
func TestWakeLine_ADecisionAndATextThatIsNotRead(t *testing.T) {
	u := &model.Undecided{CommentID: "c1", By: "Claude", Waits: "Codex"}
	for reading, after := range map[model.TextWait]string{
		model.TextUnread:    "its text needs a review before anybody gets it: start_review with kind task",
		model.TextBeingRead: "it waits for the review of its text: do not hand it out yet",
	} {
		e := &model.Event{Kind: model.EventReady, TaskKey: "DEMO-2", Unheld: true, Reading: reading, Undecided: u}
		assert.Equal(t, "DEMO-2 has a decision in comment c1 that comes first: it waits for an answer of Codex. After the answer: "+after, line(e))
		assert.False(t, (&wakeUp{}).asks(e), "the run is not asked for a reading that waits for the decision: %q", reading)
		nobody := &model.Event{Kind: model.EventNobody, TaskKey: "DEMO-2", Reading: reading, Undecided: u}
		assert.Contains(t, line(nobody), "that comes first: it waits for an answer of Codex. After the answer: "+after)
		assert.False(t, (&wakeUp{}).asks(nobody), "the heartbeat asks for no reading either: %q", reading)
	}
}
