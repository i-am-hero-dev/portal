package mcpserver_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	apitokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// runsAs makes the caller a run with this token.
func (r *rig) runsAs(tok *apitokenmodel.Token) {
	tok.RunID, tok.Scopes = "r1", []string{apitokenmodel.ScopeTasksRead, apitokenmodel.ScopeTasksWrite}
	r.as = func(ctx context.Context) context.Context { return tokenhandlers.WithToken(ctx, tok) }
}

// openOnes gives WORK-1 open questions from before there were kinds, and the comments of an
// agreement that came before them and of one that came after.
func (r *rig) openOnes() (before, after []map[string]any) {
	d := taskmodel.CommentDecision
	old, oldYes := saidOn(sessionOfClaude, d, 1, "Wait 90 minutes."), saidOn(sessionOfCodex, d, 2, "Agree.")
	yes, agree := saidOn(sessionOfClaude, d, 11, "Yes, I recommend it."), saidOn(sessionOfCodex, d, 12, "Agree.")
	own := saidOn(sessionOfClaude, d, 13, "Agree.")
	asked := time.Date(2026, 1, 2, 3, 10, 0, 0, time.UTC)
	r.work.Questions = []taskmodel.Question{
		{ID: "Q1", AskedAt: asked, Text: "Install it?", OwnerHands: "the install", Recommended: "Yes, install it."},
		{ID: "Q2", AskedAt: asked, Text: "The key?", OwnerHands: "the key", Kind: taskmodel.KindSecret},
		{ID: "Q3", AskedAt: asked, Text: "Ship it?", OwnerHands: "the yes", Commits: []string{strings.Repeat("a", 40)}},
		{ID: "Q4", AskedAt: asked, Text: "Blue?"},
		{ID: "Q5", AskedAt: asked, AnsweredAt: &asked, Text: "Done?"},
	}
	r.commented(old, oldYes, yes, agree, own)
	after = twoOf(yes, agree)
	after = append(after, map[string]any{"comment_id": own.ID.Hex(), "model": "GPT Codex"})
	return twoOf(old, oldYes), after
}

// An open question is answered by its id with what two models agreed on after it was asked;
// everything else about such a call is refused and stores nothing.
func TestMCP_AnswerAnOpenQuestionByItsID(t *testing.T) {
	r := newRig(t)
	old, said := r.openOnes()
	both, oneSession := said[:2], []map[string]any{said[0], said[2]}
	r.serve()
	one := func(q map[string]any) map[string]any { return askArgs(q) }

	for want, q := range map[string]map[string]any{
		"give kind":                      {"answer": "Yes.", "id": "Q1", "positions": both},
		"only the owner gives that":      {"answer": "Yes.", "id": "Q1", "positions": both, "kind": "money"},
		"there is no kind yes":           {"answer": "Yes.", "id": "Q1", "positions": both, "kind": "yes"},
		"older than the question":        {"id": "Q1", "kind": "install", "answer": "Yes.", "positions": old},
		"give answer":                    {"id": "Q1", "kind": "install", "positions": both},
		"of one session":                 {"answer": "Yes.", "id": "Q1", "kind": "install", "positions": oneSession},
		"the question itself stays":      {"answer": "Yes.", "id": "Q1", "kind": "install", "positions": both, "text": "Install more?"},
		"positions are two comments":     {"answer": "Yes.", "id": "Q1", "kind": "install", "positions": both[:1]},
		"is of kind secret, not install": {"answer": "Yes.", "id": "Q2", "kind": "install", "positions": both},
		"of kind secret: only the owner": {"id": "Q2", "answer": "said in the chat"},
		"approves commits or publishes":  {"answer": "Yes.", "id": "Q3", "kind": "permission", "positions": both},
		"has no owner_hands":             {"id": "Q4", "kind": "permission", "positions": both},
		"already answered":               {"answer": "Yes.", "id": "Q5", "positions": both},
		"no question Q9":                 {"answer": "Yes.", "id": "Q9", "positions": both},
	} {
		assert.Contains(t, r.refused("ask_owner", one(q)), want, want)
	}
	assert.Contains(t, r.refused("ask_owner", askArgs(map[string]any{"id": "Q4", "answer": "green"}, map[string]any{"text": "New?"})), "make two calls")

	r.tasks.QuestionDesk.EXPECT().SettleQuestions(mock.Anything, r.work.ID.Hex(), mock.MatchedBy(func(in []task.QuestionSettled) bool {
		return len(in) == 1 && in[0].QuestionID == "Q1" && in[0].Answer == "Yes." && in[0].Kind == "install" && len(in[0].Positions) == 2
	})).Return(r.work, nil).Once()
	assert.Contains(t, r.must("ask_owner", one(map[string]any{"answer": "Yes.", "id": "Q1", "kind": "install", "positions": both})), "no longer waits for it")

	r.tasks.QuestionDesk.EXPECT().SettleQuestions(mock.Anything, r.work.ID.Hex(), []task.QuestionSettled{{QuestionID: "Q4", Answer: "green, said in the chat"}}).Return(r.work, nil).Once()
	r.must("ask_owner", one(map[string]any{"id": "Q4", "answer": "green, said in the chat"}))
}

// Nobody talks to a run in a chat, and only the orchestrator's run may say what kind an old
// question asks for.
func TestMCP_ARunAnswersOpenQuestions(t *testing.T) {
	for name, c := range map[string]struct {
		role    string
		q       map[string]any
		refused string
	}{
		"words of the owner":           {"", map[string]any{"id": "Q4", "answer": "green"}, "nobody talks to a run"},
		"a run names the kind":         {"", map[string]any{"id": "Q1", "kind": "install", "answer": "Yes."}, "may not decide that"},
		"the orchestrator names it":    {apitokenmodel.RoleOrchestrator, map[string]any{"id": "Q1", "kind": "install", "answer": "Yes."}, ""},
		"the orchestrator, stale word": {apitokenmodel.RoleOrchestrator, map[string]any{"id": "Q1", "kind": "install", "answer": "Yes.", "stale": true}, "older than the question"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			before, after := r.openOnes()
			r.runsAs(&apitokenmodel.Token{RunRole: c.role, TaskID: r.work.ID.Hex(), TaskKey: r.work.Key, ProjectID: r.project.ID.Hex(), ProjectKey: r.project.Key})
			if c.q["kind"] != nil {
				c.q["positions"] = after[:2]
				if c.q["stale"] != nil {
					delete(c.q, "stale")
					c.q["positions"] = before
				}
			}
			r.serve()
			if c.refused != "" {
				assert.Contains(t, r.refused("ask_owner", askArgs(c.q)), c.refused)
				return
			}
			r.tasks.QuestionDesk.EXPECT().SettleQuestions(mock.Anything, r.work.ID.Hex(), mock.Anything).Return(r.work, nil).Once()
			r.must("ask_owner", askArgs(c.q))
		})
	}
}
