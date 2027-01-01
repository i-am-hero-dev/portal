//go:build integration

package wire

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	reactionmocks "iamhero.dev/internal/reaction/mocks"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// A task is handed over by a report or by a plain move to review; the later one
// is when its work was over.
func TestHandedOver_TheLaterOfReportAndMove(t *testing.T) {
	over := func(moves []taskmodel.StatusChange, reports ...*taskmodel.Comment) reaction.HandOver {
		id, tasks, said := bson.NewObjectID(), taskmocks.NewStorage(t), reactionmocks.NewHistory(t)
		tasks.EXPECT().FindByID(mock.Anything, id).Return(&taskmodel.Task{ID: id, StatusHistory: moves}, nil).Once()
		said.EXPECT().HandOvers(mock.Anything, id).Return(reports, nil).Once()
		at, err := handOvers{tasks, said}.HandedOver(tenant.Set(t.Context(), "alice"), id)
		require.NoError(t, err)
		return at
	}
	report := func(by, name string, at time.Time) *taskmodel.Comment {
		return &taskmodel.Comment{AuthorID: by, AuthorName: name, AuthorType: string(actor.TypeAgent), CreatedAt: at}
	}
	agent := string(actor.TypeAgent)
	assert.Zero(t, over(nil).At)

	moves := []taskmodel.StatusChange{
		{To: taskmodel.StatusReview, ChangedBy: "tok", ChangedAt: noon},
		{To: taskmodel.StatusInProgress, ChangedBy: "tok", ChangedAt: noon.Add(time.Hour)},
	}
	assert.Equal(t, noon, over(moves).At, "the move back is no hand-over")

	at := over(moves, report("tok#one", "", noon.Add(2*time.Hour)))
	assert.Equal(t, noon.Add(2*time.Hour), at.At)
	require.Len(t, at.By, 1, "moves by nobody known to be an agent are left out")
	assert.Equal(t, "tok#one", at.By[0].ID)

	// Every agent that handed over is told, and no person.
	moves = []taskmodel.StatusChange{
		{To: taskmodel.StatusReview, ChangedBy: "tok#two", ActorType: agent, ChangedAt: noon},
		{To: taskmodel.StatusReview, ChangedBy: "alice", ActorType: string(actor.TypeUser), ChangedAt: noon.Add(time.Hour)},
	}
	at = over(moves)
	assert.Equal(t, noon.Add(time.Hour), at.At)
	require.Len(t, at.By, 1)
	assert.Equal(t, "tok#two", at.By[0].ID)
	assert.Equal(t, noon, at.By[0].At)

	// Two reports on a task in review: the first is not hidden by the second.
	at = over(moves, report("tok#three", "", noon.Add(2*time.Hour)), report("tok#four", "", noon.Add(3*time.Hour)))
	assert.Len(t, at.By, 3)

	// A client that gives no session is told by its name, in a report and in a move.
	moves = []taskmodel.StatusChange{{To: taskmodel.StatusReview, ChangedBy: "tok", ActorName: "MCP · Codex · key 1", ActorType: agent, ChangedAt: noon}}
	at = over(moves, report("tok", "MCP · Codex · key 2", noon.Add(time.Hour)), report("tok", "MCP · Claude · key 3", noon.Add(2*time.Hour)))
	var codex int
	for _, by := range at.By {
		if by.Codex {
			codex++
		}
	}
	assert.Len(t, at.By, 3)
	assert.Equal(t, 2, codex, "the Claude one is not")
}

// The released claims come along: they show who worked when the intervals do not.
func TestHandedOver_TellsTheReleasedClaims(t *testing.T) {
	id, tasks, said := bson.NewObjectID(), taskmocks.NewStorage(t), reactionmocks.NewHistory(t)
	tasks.EXPECT().FindByID(mock.Anything, id).Return(&taskmodel.Task{ID: id, ClaimLog: []taskmodel.ClaimEvent{
		{Action: taskmodel.ClaimActionClaimed, ByID: "tok#one", At: noon},
		{Action: taskmodel.ClaimActionReleased, ByID: "tok#one", HolderID: "tok#one", At: noon.Add(time.Hour)},
	}}, nil).Once()
	said.EXPECT().HandOvers(mock.Anything, id).Return(nil, nil).Once()
	got, err := handOvers{tasks, said}.HandedOver(tenant.Set(t.Context(), "alice"), id)
	require.NoError(t, err)
	assert.Equal(t, []taskmodel.ClaimSpan{{ActorID: "tok#one", From: noon, To: noon.Add(time.Hour), Own: true}}, got.Claims)
	assert.Empty(t, got.By, "a claim is no hand-over")
}
