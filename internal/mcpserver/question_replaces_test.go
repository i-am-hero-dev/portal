package mcpserver

import (
	"testing"

	"github.com/stretchr/testify/require"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestRefuseRunReplaces(t *testing.T) {
	run := tokenhandlers.WithToken(t.Context(), &tokenmodel.Token{RunID: "run-1"})
	person := tokenhandlers.WithToken(t.Context(), &tokenmodel.Token{})
	none, agreed := []sides{{}}, []sides{{said: make([]taskmodel.Position, 2)}}
	chat := []QuestionIn{{Text: "Color?", Answer: "Red", Replaces: "Q1"}}
	require.ErrorContains(t, refuseRunReplaces(run, chat, none), "a run has no answer of the owner")
	require.NoError(t, refuseRunReplaces(person, chat, none))
	require.NoError(t, refuseRunReplaces(run, []QuestionIn{{Text: "Color?", Replaces: "Q1"}}, none), "it may ask")
	require.NoError(t, refuseRunReplaces(run, []QuestionIn{{Text: "Color?", Answer: "Red"}}, none))
	require.NoError(t, refuseRunReplaces(run, chat, agreed), "what two models agreed on is checked by the task service")
}
