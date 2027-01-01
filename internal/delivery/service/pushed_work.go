package service

import (
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/taskkey"
)

// SetPushedWork has w told of new work of a task; call it before the webhook is served.
func (s *Service) SetPushedWork(w delivery.PushedWork) { s.pushedWork = w }

// readyWork are the commits of a push that are the work of the task key and are not
// marked as unfinished.
func readyWork(p *delivery.Push, key, projectKey string) []string {
	var out []string
	for i := range p.Commits {
		c := &p.Commits[i]
		if !model.Unfinished(firstLine(c.Message)) && slices.Contains(taskkey.OfMessage(c.Message, projectKey), key) {
			out = append(out, c.SHA)
		}
	}
	return out
}

// tellPushed tells of new work of the task. A failure is logged only, GitHub must not
// send the event again for it. A zero taskID: there is no such task.
func (s *Service) tellPushed(t *target, key string, taskID bson.ObjectID, w delivery.PushedWorkOf) {
	if s.pushedWork == nil || taskID.IsZero() {
		return
	}
	if err := s.pushedWork.Pushed(t.ctx, taskID, w); err != nil {
		logctx.L(t.ctx, s.cfg.Logger).Warn("delivery: pushed work gets no review by itself", zap.String("task", key), zap.Error(err))
	}
}
