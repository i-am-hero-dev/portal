package apps

import (
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/questiontriage"
	tasksvc "iamhero.dev/internal/task/service"
)

// hookQuestionTriage turns the sorting of agents' questions on. It needs the
// switch, an Anthropic key and Temporal; without any of them every question
// goes straight to the owner.
func hookQuestionTriage(tasks *tasksvc.TaskService, tc client.Client, cfg *config.Config, log *zap.Logger) {
	if !cfg.LLM.QuestionTriageOn() || tc == nil {
		log.Info("question triage off: it needs QUESTION_TRIAGE_ENABLED, an Anthropic key and Temporal")
		return
	}
	tasks.SetQuestionTriage(questiontriage.NewStarter(tc, cfg.Temporal.TaskQueue))
	log.Info("question triage on", zap.String("model", questiontriage.Model))
}
