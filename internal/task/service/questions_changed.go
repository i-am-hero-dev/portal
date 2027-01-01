package service

import (
	"context"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// QuestionsChanged tells the pages and the listeners of task events that the questions of t
// changed, as AskQuestions does. It reads the tenant without a panic: it runs in a Temporal activity. It is for code that adds a question in one conditional
// write of storage (the filing of an epic QA round), where the service cannot do the write.
func (s *TaskService) QuestionsChanged(ctx context.Context, t *model.Task) {
	s.publishEvent(ctx, "task.updated", tenant.Get(ctx), t, "questions")
}
