package mcpserver_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	apitokenmodel "iamhero.dev/internal/apitoken/model"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/taskread"
	"iamhero.dev/pkg/actor"
)

func readingAnswer(more map[string]any) map[string]any {
	args := map[string]any{"task_key": "WORK-1", "reading_id": "", "outcome": "ready", "goal": "g", "fit": "f", "size": "s", "done": "d", "states": []string{}, "races": []string{"two starts"}, "tests": []string{}, "out_of_scope": []string{}}
	for k, v := range more {
		args[k] = v
	}
	return args
}

// asReader makes the call one of a hosted run that reads the task for the reading.
func (g *gateToolRig) asReader(run, reading bson.ObjectID) {
	tok := &apitokenmodel.Token{
		RunID: run.Hex(), RunRole: apitokenmodel.RoleReviewer, TaskID: g.work.ID.Hex(), TaskKey: "WORK-1", ProjectID: g.project.ID.Hex(),
		Role: apitokenmodel.KeyTechnicalLead, Scopes: apitokenmodel.RoleScopes(apitokenmodel.KeyTechnicalLead), ReviewKeys: []string{"WORK-1"}, ReviewID: reading.Hex(), Reads: true,
	}
	g.as = func(ctx context.Context) context.Context { return tokenhandlers.WithToken(ctx, tok) }
}

// A hosted reader answers for the reading that its token names, as the session of its run.
// What it says goes to the service as given, and the tool tells what came of it.
func TestMCP_AnswerOfAHostedReader(t *testing.T) {
	g := newGateToolRig(t)
	run, id := bson.NewObjectID(), bson.NewObjectID()
	g.asReader(run, id)
	want := &taskread.Answer{Outcome: "back", Goal: "g", Fit: "f", Size: "s", Done: "d", Points: []string{"split it"}, States: []string{}, Races: []string{"two starts"}, Tests: []string{}, OutOfScope: []string{}, Tier: "fix"}
	g.reader.EXPECT().Answer(mock.MatchedBy(func(ctx context.Context) bool {
		return strings.HasSuffix(actor.FromContext(ctx, "").ID, "#"+runnermodel.CommitReviewer(run))
	}), mock.Anything, id, runnermodel.CommitReviewer(run), want).Return(true, "the predicted tier is fix now", nil).Once()
	g.start()
	text := g.must("answer_reading", readingAnswer(map[string]any{"outcome": "back", "points": []string{"split it"}, "tier": "fix"}))
	assert.Contains(t, text, "the text changed while you read it, so it will be read again; the predicted tier is fix now")
	assert.Contains(t, text, id.Hex())
}

// A refusal of the service is shown: nothing of it is lost on the way.
func TestMCP_AnswerRefused(t *testing.T) {
	g := newGateToolRig(t)
	g.asReader(bson.NewObjectID(), bson.NewObjectID())
	g.reader.EXPECT().Answer(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(false, "", errors.New("the answer is saved, send it again")).Once()
	g.start()
	assert.Contains(t, g.refused("answer_reading", readingAnswer(nil)), "send it again")
}

// An open session answers under its own id, which it has to give.
func TestMCP_AnswerOfAnOpenSession(t *testing.T) {
	g := newGateToolRig(t)
	g.work.Reading = &taskmodel.Reading{ID: bson.NewObjectID(), SessionID: "codex-0199-ab"}
	args := readingAnswer(map[string]any{"reading_id": g.work.Reading.ID.Hex()})
	g.reader.EXPECT().Answer(mock.Anything, mock.Anything, g.work.Reading.ID, "codex-0199-ab", mock.Anything).Return(false, "", nil).Once()
	g.start()
	assert.Contains(t, g.refused("answer_reading", args), "Pass your own session_id")
	args["session_id"] = "codex-0199-ab"
	g.must("answer_reading", args)
}
