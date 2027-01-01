package mcpserver_test

import (
	"context"
	"fmt"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// The two sessions that discuss a decision.
const (
	sessionOfClaude = "tok#7-100-5"
	sessionOfCodex  = "tok#codex-1"
)

// saidOn is a comment of an agent's session on a task, written so many minutes into the day.
func saidOn(session, kind string, minute int, body string) *taskmodel.Comment {
	return &taskmodel.Comment{
		ID: bson.NewObjectID(), Type: kind, AuthorType: string(actor.TypeAgent), AuthorID: session, AuthorName: "agent",
		Body: body, CreatedAt: time.Date(2026, 1, 2, 3, minute, 0, 0, time.UTC),
	}
}

// twoOf are the positions of a call: a comment of Claude and one of Codex.
func twoOf(claude, codex *taskmodel.Comment) []map[string]any {
	return []map[string]any{{"comment_id": claude.ID.Hex(), "model": "Claude Opus"}, {"comment_id": codex.ID.Hex(), "model": "GPT Codex"}}
}

// commented is what the task's comments are when a tool reads them.
func (r *rig) commented(comments ...*taskmodel.Comment) {
	r.comments.CommentService.EXPECT().ListByTask(mock.Anything, r.work.ID.Hex()).Return(comments, nil).Maybe()
}

// asks expects one set of new questions, which are stored as Q1, Q2 and so on, and keeps
// what the service was given.
func (r *rig) asks(got *[]task.QuestionInput) {
	r.tasks.QuestionDesk.EXPECT().AskQuestions(mock.Anything, r.work.ID.Hex(), mock.Anything).RunAndReturn(
		func(_ context.Context, _ string, in []task.QuestionInput) (*taskmodel.Task, []taskmodel.Question, error) {
			*got = in
			added := make([]taskmodel.Question, len(in))
			for i := range in {
				added[i] = taskmodel.Question{ID: fmt.Sprintf("Q%d", i+1)}
				if in[i].Answer != "" {
					added[i].AnsweredAt = &time.Time{}
				}
			}
			return r.work, added, nil
		}).Once()
}

// askArgs is an ask_owner call on WORK-1.
func askArgs(questions ...map[string]any) map[string]any {
	return map[string]any{"task_key": "WORK-1", "questions": questions}
}
