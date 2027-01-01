package mcpserver_test

import (
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	apitokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

const whatHappened = "Pull request #12 is merged as a1b2c3d4."

// unneeded gives WORK-1 the open access question Q1, asked at 03:10, and returns the call
// that closes it with two comments.
func (r *rig) unneeded(first, second *taskmodel.Comment, more ...*taskmodel.Comment) map[string]any {
	asked := time.Date(2026, 1, 2, 3, 10, 0, 0, time.UTC)
	r.work.Questions = []taskmodel.Question{{ID: "Q1", AskedAt: asked, Text: "May I merge?", OwnerHands: "the merge", Kind: taskmodel.KindAccess}}
	r.commented(append(more, first, second)...)
	return map[string]any{"id": "Q1", "no_longer_needed": true, "answer": whatHappened, "positions": twoOf(first, second)}
}

// closing are a first word older than the question and an agreement that is newer.
func closing() (first, second *taskmodel.Comment) {
	return saidOn(sessionOfClaude, taskmodel.CommentDecision, 5, "It is merged, close it."), saidOn(sessionOfCodex, taskmodel.CommentDecision, 11, "Agree: I read the pull request.")
}

func with(q map[string]any, field string, value any) map[string]any {
	out := maps.Clone(q)
	out[field] = value
	return out
}

func (r *rig) closes() {
	r.tasks.QuestionDesk.EXPECT().CloseUnneeded(mock.Anything, r.work.ID.Hex(), mock.MatchedBy(func(in []task.QuestionSettled) bool {
		return len(in) == 1 && in[0].QuestionID == "Q1" && in[0].Answer == whatHappened && len(in[0].Positions) == 2
	})).Return(r.work, nil).Once()
}

func TestMCP_CloseUnneeded(t *testing.T) {
	r := newRig(t)
	q := r.unneeded(closing())
	r.serve()
	for _, call := range []map[string]any{q, with(q, "kind", "access")} {
		r.closes()
		assert.Contains(t, r.must("ask_owner", askArgs(call)), "This is no yes of the owner")
	}
	for want, call := range map[string]map[string]any{
		"give its id":                with(q, "id", " "),
		"nothing of a new question":  with(q, "merge_pr", "acme/app#12"),
		"the question itself stays":  with(q, "text", "May I?"),
		"say in answer what":         with(q, "answer", "  "),
		"is of kind access, not mon": with(q, "kind", "money"),
		"no question Q9":             with(q, "id", "Q9"),
	} {
		assert.Contains(t, r.refused("ask_owner", askArgs(call)), want)
	}
	assert.Contains(t, r.refused("ask_owner", askArgs(q, map[string]any{"id": "Q1", "answer": "Yes."})), "make two calls")
	assert.Contains(t, r.refused("ask_owner", askArgs(with(q, "no_longer_needed", false))), "only the owner gives that", "an answer to it stays the owner's")
}

func TestMCP_CloseUnneeded_WhatStaysWithTheOwner(t *testing.T) {
	at := time.Now()
	for name, c := range map[string]struct {
		change func(s *taskmodel.Task, q *taskmodel.Question)
		want   string
	}{
		"a secret":       {func(_ *taskmodel.Task, q *taskmodel.Question) { q.Kind = taskmodel.KindSecret }, "of kind secret: only the owner closes it"},
		"no stored kind": {func(_ *taskmodel.Task, q *taskmodel.Question) { q.Kind = "" }, "without a kind"},
		"commits":        {func(_ *taskmodel.Task, q *taskmodel.Question) { q.Commits = []string{strings.Repeat("a", 40)} }, "approves commits or publishes"},
		"asked again":    {func(_ *taskmodel.Task, q *taskmodel.Question) { q.AsksAgain = "Q0" }, "the owner asked for it again"},
		"answered":       {func(_ *taskmodel.Task, q *taskmodel.Question) { q.AnsweredAt = &at }, "already answered"},
		"in triage": {func(_ *taskmodel.Task, q *taskmodel.Question) {
			q.Triage = &taskmodel.QuestionTriage{State: taskmodel.TriagePending}
		}, "is not with the owner"},
		"cancelled": {func(s *taskmodel.Task, _ *taskmodel.Question) { s.Status = taskmodel.StatusCancelled }, "is cancelled"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			q := r.unneeded(closing())
			c.change(r.work, &r.work.Questions[0])
			r.serve()
			assert.Contains(t, r.refused("ask_owner", askArgs(with(q, "kind", "access"))), c.want)
		})
	}
}

func TestMCP_CloseUnneeded_OneModelIsNotEnough(t *testing.T) {
	d := taskmodel.CommentDecision
	first, _ := closing()
	for want, second := range map[string]*taskmodel.Comment{
		"of one session":                        saidOn(sessionOfClaude, d, 11, "Agree."),
		"does not agree":                        saidOn(sessionOfCodex, d, 11, "It is still open."),
		"older than the question":               saidOn(sessionOfCodex, d, 9, "Agree."),
		"Only an agreement written after the q": saidOn(sessionOfCodex, d, 10, "Agree."), // in the same moment
		"of type decision, or a review":         saidOn(sessionOfCodex, taskmodel.CommentProgress, 11, "Agree."),
		"so nothing is settled":                 saidOn(sessionOfCodex, taskmodel.CommentReview, 11, "Agree."),
	} {
		t.Run(want, func(t *testing.T) {
			r := newRig(t)
			q := r.unneeded(first, second)
			r.serve()
			assert.Contains(t, r.refused("ask_owner", askArgs(q)), want)
		})
	}
	r := newRig(t)
	a, b := closing()
	q := r.unneeded(a, b)
	r.serve()
	assert.Contains(t, r.refused("ask_owner", askArgs(with(q, "positions", nil))), "give both comments")
	one := twoOf(a, b)
	one[1]["model"] = "claude opus"
	assert.Contains(t, r.refused("ask_owner", askArgs(with(q, "positions", one))), "are one model")
	assert.Contains(t, r.refused("ask_owner", askArgs(with(q, "positions", twoOf(a, saidOn(sessionOfCodex, d, 12, "Agree."))))), "has no comment")
}

func TestMCP_CloseUnneeded_WhoMay(t *testing.T) {
	write := []string{apitokenmodel.ScopeTasksRead, apitokenmodel.ScopeTasksWrite}
	run := func(role, project string) *apitokenmodel.Token {
		return &apitokenmodel.Token{RunID: "r1", RunRole: role, ProjectKey: project, Scopes: write, TaskKey: "WORK-1"}
	}
	for name, c := range map[string]struct {
		tok  *apitokenmodel.Token
		want string
	}{
		"a session":                       {&apitokenmodel.Token{Scopes: write}, ""},
		"the orchestrator run":            {run(apitokenmodel.RoleOrchestrator, "WORK"), ""},
		"another run":                     {run("", "WORK"), "a run closes no question of the owner"},
		"the orchestrator run of another": {run(apitokenmodel.RoleOrchestrator, "OTHER"), "only tasks of project OTHER"},
		"a read-only token":               {&apitokenmodel.Token{Scopes: write[:1]}, "lacks"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			q := r.unneeded(closing())
			c.tok.TaskID, c.tok.ProjectID = r.work.ID.Hex(), r.project.ID.Hex()
			r.as = asToken(c.tok)
			r.serve()
			if c.want != "" {
				assert.Contains(t, r.refused("ask_owner", askArgs(q)), c.want)
				return
			}
			r.closes()
			r.must("ask_owner", askArgs(q))
		})
	}
	r := newRig(t)
	q := r.unneeded(closing())
	r.hasNot("OTHER-1") // a task outside the token's projects
	r.serve()
	assert.Contains(t, r.refused("ask_owner", map[string]any{"task_key": "OTHER-1", "questions": []map[string]any{q}}), "not found")
}

func TestMCP_GetTask_SaysWhoClosedAQuestion(t *testing.T) {
	r := newRig(t)
	r.unneeded(closing())
	at := time.Now()
	q := &r.work.Questions[0]
	q.Answer, q.AnsweredWith, q.AnsweredAt, q.RecordedBy = whatHappened, taskmodel.AnswerMoot, &at, "work agent"
	q.Positions = []taskmodel.Position{{Model: "Claude Opus"}, {Model: "GPT Codex"}}
	r.serve()
	assert.Contains(t, r.must("get_task", map[string]any{"task_key": "WORK-1"}), `"closed":"closed as no longer needed by Claude Opus and GPT Codex"`)
	q.RecordedBy = ""
	assert.NotContains(t, r.must("get_task", map[string]any{"task_key": "WORK-1"}), `"closed":`, "iamhero closed it")
}
