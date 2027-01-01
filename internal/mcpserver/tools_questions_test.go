package mcpserver

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	taskmodel "iamhero.dev/internal/task/model"
)

func TestCheckEvidence(t *testing.T) {
	full := QuestionIn{Text: "Repo or vault?", Tried: "the docs name no place", Recommended: "the repo", Why: "the repo is public"}
	require.NoError(t, checkEvidence(nil), "the service refuses an empty call itself")
	require.NoError(t, checkEvidence([]QuestionIn{full, {Text: "Gap?", Answer: "120 min"}}))

	err := checkEvidence([]QuestionIn{{Text: "Repo or vault?", Why: "x"}, full, {Text: "Gap?", Tried: " \n", Recommended: "90 min", Answer: "  "}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "question 1 has no tried, recommended; question 3 has no tried, why.")
	assert.NotContains(t, err.Error(), "question 2")
	assert.Contains(t, err.Error(), "Nothing was stored")
}

// get_task tells the agent where a question is: being sorted, back with the
// reason and the question it repeats, or with the owner.
func TestQuestionsView_Triage(t *testing.T) {
	q := func(id string, tr *taskmodel.QuestionTriage) taskmodel.Question {
		return taskmodel.Question{ID: id, Text: id, Triage: tr}
	}
	got := questionsView(&taskmodel.Task{Questions: []taskmodel.Question{
		q("Q1", &taskmodel.QuestionTriage{State: taskmodel.TriagePending}),
		q("Q2", &taskmodel.QuestionTriage{State: taskmodel.TriageReturned, Reason: "Run both."}),
		q("Q3", &taskmodel.QuestionTriage{State: taskmodel.TriageReturned, Reason: "Same.", DuplicateTask: "DEMO-2", DuplicateID: "Q4"}),
		q("Q5", &taskmodel.QuestionTriage{State: taskmodel.TriageOwner, Reason: "Costs money."}),
	}})
	require.Len(t, got, 4)
	assert.Equal(t, "in_triage", got[0].Status)
	assert.Equal(t, "returned", got[1].Status)
	assert.Equal(t, "Run both.", got[1].Returned)
	assert.Equal(t, "DEMO-2 Q4", got[2].Duplicate)
	assert.Equal(t, "open", got[3].Status)
	assert.Empty(t, got[3].Returned)
}

// An open question needs what two models said, or what only the owner can give.
func TestCheckSettled(t *testing.T) {
	both := []PositionIn{{CommentID: "a", Model: "Claude"}, {CommentID: "b", Model: "Codex"}}
	require.NoError(t, checkSettled([]QuestionIn{
		{Text: "Blue?", Positions: both},
		{Text: "Blue?", Positions: both, Answer: "blue"},
		{Text: "Blue?", Answer: "blue, said in the chat"},
		{Text: "The key?", OwnerHands: "the key of the mail service", Kind: "secret"},
		{Text: "Install it?", OwnerHands: "the install of a script", Kind: "install", Positions: both},
		{Text: "Publish?", OwnerHands: "the yes", Publish: &PublishIn{}},
	}))
	for want, q := range map[string]QuestionIn{
		"question 2 has no positions": {Text: "Blue?", OwnerHands: " \n", Answer: " "},
		"owner_hands needs a kind":    {Text: "Blue?", OwnerHands: "the key"},
		"there is no kind yes":        {Text: "Blue?", OwnerHands: "the key", Kind: "yes"},
		"kind goes with owner_hands":  {Text: "Blue?", Kind: "permission", Positions: both},
		"two models settle the kind":  {Text: "Blue?", OwnerHands: "a script", Kind: "install", Answer: "yes"},
		"only the owner approves":     {Text: "Blue?", OwnerHands: "the yes", Kind: "permission", Positions: both, Commits: []string{"a1b2c3d4"}},
		"positions are two comments":  {Text: "Blue?", Positions: both[:1]},
		"goes alone":                  {Text: "Blue?", OwnerHands: "the key", Kind: "secret", Positions: both},
	} {
		err := checkSettled([]QuestionIn{{Text: "ok", Positions: both}, q})
		require.ErrorContains(t, err, want)
		assert.Contains(t, err.Error(), "Nothing was stored")
	}
}
