// Package view — sheet_handler.go serves the task side sheet: the
// schedule, the activity log, the agent details and the chat shown to the
// right of the task on wide screens (over it on narrow ones). Loaded lazily
// so the task page itself stays as fast as before.
package view

import (
	"context"
	"errors"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// sheet renders one tab of the side sheet (?tab=activity|agent|sessions|assistant);
// any other name shows Activity.
func (h *CommentHandler) sheet(c fiber.Ctx) error {
	taskID := c.Params("id")
	t, err := h.taskSvc.GetByID(c.Context(), taskID)
	if err != nil {
		return err
	}
	data := views.SheetData{TaskID: taskID, Tab: c.Query("tab")}
	// Sessions are loaded for every tab: the Sessions tab exists only when
	// there are some, and a stale ?tab=sessions falls back to Activity.
	if c.Query("part") != "log" || data.Tab != "activity" {
		h.addSessions(c.Context(), t, &data)
	}
	if data.Tab == "sessions" && len(data.Sessions) == 0 {
		data.Tab = ""
	}
	switch data.Tab {
	case "assistant":
		// The Assistant tab loads its own panel (internal/assistant).
	case "sessions":
		// Rendered from data.Sessions, loaded above.
	case "agent":
		comments, lerr := h.panelComments(c.Context(), t, task.AgentNotes)
		if lerr != nil {
			return lerr
		}
		data.Agent = views.BuildAgent(t, comments, utc.Now(), h.readerOf(c.Context(), views.AgentPeople(t)))
		h.addAgentActivity(c.Context(), t, &data.Agent)
	default:
		data.Tab = "activity"
		comments, lerr := h.panelComments(c.Context(), t, task.ActivityComments)
		if lerr != nil {
			return lerr
		}
		data.Events = views.BuildActivity(t, comments, h.readerOf(c.Context(), views.ActivityPeople(t, comments)))
		data.Comments = len(comments)
	}
	if c.Query("part") == "log" && data.Tab == "activity" {
		return renderTempl(c, views.ActivityLog(data))
	}
	return renderTempl(c, views.TaskSheet(data))
}

// PanelReader reads the comments that one panel of the task page shows.
type PanelReader interface {
	PanelComments(context.Context, *model.Task, task.CommentPanel) ([]*model.Comment, error)
}

// panelComments uses projected reads for the built-in service. Other
// implementations can still serve the panels through their normal read.
func (h *CommentHandler) panelComments(ctx context.Context, t *model.Task, panel task.CommentPanel) ([]*model.Comment, error) {
	if svc, ok := h.commentSvc.(PanelReader); ok {
		return svc.PanelComments(ctx, t, panel)
	}
	return h.commentSvc.ListByTask(ctx, t.ID.Hex())
}

// release drops the claim from the task page (a person may release any
// claim) and shows the Agent tab again.
func (h *CommentHandler) release(c fiber.Ctx) error {
	taskID := c.Params("id")
	if _, err := h.taskSvc.Release(c.Context(), taskID); err != nil {
		return err
	}
	c.Request().URI().QueryArgs().Set("tab", "agent")
	return h.sheet(c)
}

// report renders the pinned progress report card (empty when none).
func (h *CommentHandler) report(c fiber.Ctx) error {
	taskID := c.Params("id")
	t, err := h.taskSvc.GetByID(c.Context(), taskID)
	if err != nil {
		return err
	}
	comments, err := h.panelComments(c.Context(), t, task.ReportComments)
	if err != nil {
		return err
	}
	data := views.BuildReports(taskID, comments, h.readerOf(c.Context(), views.CommentPeople(comments))).WithTask(t)
	// The delivery record is optional evidence: no record, or a storage
	// failure, only means the report shows no delivery lines.
	if h.deliveries != nil {
		rec, derr := h.deliveries.Get(c.Context(), t.ID)
		switch {
		case derr == nil:
			data = data.WithDelivery(views.NewDeliveryView(rec, t.WorkStatus()))
		case !errors.Is(derr, delivery.ErrNotFound):
			logctx.L(c.Context(), h.log).Warn("delivery record unavailable for report", zap.String("taskID", t.ID.Hex()), zap.Error(derr))
		}
	}
	if h.prices != nil && len(data.Reviews) > 0 {
		usd, perr := h.prices.ReviewPrices(c.Context(), t.ID)
		if perr != nil {
			logctx.L(c.Context(), h.log).Warn("prices of the reviews unavailable", zap.String("taskID", t.ID.Hex()), zap.Error(perr))
		}
		data = data.WithReviewPrices(usd)
	}
	return renderTempl(c, views.ReportCard(data))
}
