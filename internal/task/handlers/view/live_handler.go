// Package view — live_handler.go serves the agent liveness line of the task
// page and feeds the Agent tab with hook events (internal/agentevent).
package view

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	evmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// CommentOption configures optional collaborators of CommentHandler.
type CommentOption func(*CommentHandler)

// WithAgentEvents enables the liveness line and the hook-event feed. Without
// it (tests, a hub without hooks) both are simply absent.
func WithAgentEvents(r agentevent.Reader) CommentOption {
	return func(h *CommentHandler) { h.events = r }
}

// live renders #task-live: the one-line liveness of the task, or an empty
// element when no session was ever bound to it. A read failure is logged
// and shows nothing; a missing hint must not break the task page.
func (h *CommentHandler) live(c fiber.Ctx) error {
	taskID := c.Params("id")
	t, err := h.taskSvc.GetByID(c.Context(), taskID)
	if err != nil {
		return err
	}
	var v *views.LivenessView
	if h.events != nil {
		l, ok, lerr := h.livenessOf(c.Context(), t)
		if lerr != nil {
			logctx.L(c.Context(), h.log).Warn("agent liveness unavailable", zap.String("taskID", taskID), zap.Error(lerr))
		} else if ok {
			lv := views.BuildLiveness(l, utc.Now())
			v = &lv
		}
	}
	return renderTempl(c, views.LiveFragment(taskID, v))
}

// addAgentActivity fills the Agent tab with liveness and hook events.
func (h *CommentHandler) addAgentActivity(ctx context.Context, t *model.Task, pane *views.AgentPane) {
	if h.events == nil {
		return
	}
	feed, err := h.events.FeedFor(ctx, t.ID)
	if err != nil {
		logctx.L(ctx, h.log).Warn("agent feed unavailable", zap.String("taskID", t.ID.Hex()), zap.Error(err))
		return
	}
	l, ok, err := h.livenessOf(ctx, t)
	if err != nil {
		logctx.L(ctx, h.log).Warn("agent liveness unavailable", zap.String("taskID", t.ID.Hex()), zap.Error(err))
	}
	if ok {
		pane.AddActivity(&l, feed, utc.Now())
		return
	}
	pane.AddActivity(nil, feed, utc.Now())
}

// livenessOf looks the liveness of one task up.
func (h *CommentHandler) livenessOf(ctx context.Context, t *model.Task) (evmodel.Liveness, bool, error) {
	m, err := h.events.LivenessFor(ctx, []bson.ObjectID{t.ID})
	if err != nil {
		return evmodel.Liveness{}, false, err
	}
	l, ok := m[t.ID]
	return l, ok, nil
}
