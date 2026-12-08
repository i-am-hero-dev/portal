// Package view — sheet_handler.go serves the task side sheet: the
// activity log and debug details shown to the right of the task on wide
// screens (below it on narrow ones). Loaded lazily so the task page
// itself stays as fast as before.
package view

import (
	"errors"
	"strings"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/utc"
)

// sheet renders one tab of the side sheet (?tab=activity|agent|assistant|debug).
func (h *CommentHandler) sheet(c fiber.Ctx) error {
	taskID := c.Params("id")
	t, err := h.taskSvc.GetByID(c.Context(), taskID)
	if err != nil {
		return err
	}
	data := views.SheetData{TaskID: taskID, Tab: c.Query("tab")}
	// Sessions are loaded for every tab: the Sessions tab exists only when
	// there are some, and a stale ?tab=sessions falls back to Activity.
	h.addSessions(c.Context(), t, &data)
	if data.Tab == "sessions" && len(data.Sessions) == 0 {
		data.Tab = ""
	}
	switch data.Tab {
	case "assistant":
		// The Assistant tab loads its own panel (internal/assistant).
	case "sessions":
		// Rendered from data.Sessions, loaded above.
	case "agent":
		comments, lerr := h.commentSvc.ListByTask(c.Context(), taskID)
		if lerr != nil {
			return lerr
		}
		data.Agent = views.BuildAgent(t, comments, utc.Now())
		h.addAgentActivity(c.Context(), t, &data.Agent)
	case "debug":
		// Depth: walk up the parents (at most MaxTaskDepth hops).
		depth := 1
		cur := t
		for cur.ParentTaskID != nil && depth < task.MaxTaskDepth {
			if cur, err = h.taskSvc.GetByID(c.Context(), cur.ParentTaskID.Hex()); err != nil {
				return err
			}
			depth++
		}
		// Task keys are "<PROJECT>-<n>".
		key, _, _ := strings.Cut(t.Key, "-")
		data.Debug, data.Raw = views.BuildDebug(t, key, depth, task.MaxTaskDepth)
	default:
		data.Tab = "activity"
		comments, lerr := h.commentSvc.ListByTask(c.Context(), taskID)
		if lerr != nil {
			return lerr
		}
		data.Events = views.BuildActivity(t, comments)
		data.Comments = len(comments)
	}
	if c.Query("part") == "log" && data.Tab == "activity" {
		return renderTempl(c, views.ActivityLog(data))
	}
	return renderTempl(c, views.TaskSheet(data))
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
	comments, err := h.commentSvc.ListByTask(c.Context(), taskID)
	if err != nil {
		return err
	}
	data := views.BuildReports(taskID, comments).WithTask(t)
	// The delivery record is optional evidence: no record, or a storage
	// failure, only means the report shows no delivery lines.
	if h.deliveries != nil {
		rec, derr := h.deliveries.Get(c.Context(), t.ID)
		switch {
		case derr == nil:
			data = data.WithDelivery(views.NewDeliveryView(rec, t.Status))
		case !errors.Is(derr, delivery.ErrNotFound):
			h.log.Warn("delivery record unavailable for report", zap.String("taskID", t.ID.Hex()), zap.Error(derr))
		}
	}
	return renderTempl(c, views.ReportCard(data))
}
