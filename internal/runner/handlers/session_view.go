package handlers

import (
	"context"
	"strconv"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"
	"github.com/i-am-hero-dev/agents/agent"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/views"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// SetSessionReader enables the stored session page.
func (h *Handler) SetSessionReader(s service.SessionReader) { h.reader = &s }

func (h *Handler) sessionPage(c fiber.Ctx) error {
	noStore(c)
	if h.reader == nil {
		return runner.ErrRunNotFound
	}
	panel := c.Get("HX-Target") == "runner-session"
	var after *int64
	var from int64
	if panel && c.Query("v") == views.SessionListVersion {
		pos, err := strconv.ParseInt(c.Query("after"), 10, 64)
		if err != nil || pos < 0 {
			return fiber.ErrBadRequest
		}
		after = &pos
		// Lines older than the page has are sent whole, not as placeholders.
		if v := c.Query("from"); v != "" {
			if from, err = strconv.ParseInt(v, 10, 64); err != nil || from < 0 {
				return fiber.ErrBadRequest
			}
		}
	}
	snap, err := h.reader.Read(c.Context(), c.Params("id"), after)
	if err != nil {
		return err
	}
	caps := agent.Capabilities{Keep: snap.Run.KeeperSession}
	d := views.StoredSession(snap.Run, snap.Rows, caps, snap.Offline)
	d.LastSeen = snap.LastSeen
	d.Window(snap.SessionPage)
	if after != nil && *after <= snap.Cursor {
		d.After, d.From = *after, from
	}
	d.Approvals = views.ApprovalsOf(snap, actor.Person(c.Context()))
	// Redrawing unchanged cards would drop the keyboard focus from a button.
	d.SameApprovals = c.Query("cards") == d.Approvals.Version()
	d.SameGoal = c.Query("goal") == views.GoalVersion(d.Run)
	shown, says := c.Queries()["answer"]
	d.SameAnswer = says && shown == d.AnswerVersion()
	d.TakeOver = views.TakeOverOf(snap, seatPerson(c), &views.RunsData{Now: utc.Now()})
	d.SameTakeOver = c.Query("take") == d.TakeOver.Version()
	d.Messages = views.MessagesOf(snap, actor.Person(c.Context()))
	if panel {
		d.MessagesChange = d.Messages.Refresh(c.Query("sent"))
		return renderHTML(c, views.SessionUpdate(d))
	}
	d.WokenBy = h.wokenBy(c.Context(), snap.Run)
	return renderHTML(c, views.SessionPage(d))
}

// WokenBy shows what started the run of an orchestrator.
type WokenBy interface {
	WokenBy(ctx context.Context, runID bson.ObjectID) (templ.Component, error)
}

// SetWokenBy lets the page of an orchestrator run say what started it.
func (h *Handler) SetWokenBy(w WokenBy) { h.woken = w }

// wokenBy returns nil for a run of nobody's orchestrator. The page is worth
// showing without the reason.
func (h *Handler) wokenBy(ctx context.Context, r *model.Run) templ.Component {
	if h.woken == nil || r.Orchestrator == nil {
		return nil
	}
	out, err := h.woken.WokenBy(ctx, r.ID)
	if err != nil {
		logctx.L(ctx, h.log).Warn("what woke the orchestrator run cannot be read", zap.String("run", r.ID.Hex()), zap.Error(err))
		return nil
	}
	return out
}

// renderTakeOver answers a press of Take over on the session page.
func (h *Handler) renderTakeOver(c fiber.Ctx, msg string) error {
	noStore(c)
	if h.reader == nil {
		return runner.ErrRunNotFound
	}
	snap, err := h.reader.Read(c.Context(), c.Params("run"), nil)
	if err != nil {
		return err
	}
	d := views.TakeOverOf(snap, seatPerson(c), &views.RunsData{Now: utc.Now()})
	d.Error = msg
	return renderHTML(c, views.SessionTakeOver(d, false))
}
