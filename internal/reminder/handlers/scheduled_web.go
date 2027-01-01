package handlers

import (
	"context"
	"errors"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/reminder"
	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/internal/reminder/views"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// SessionLister lists the tenant's sessions for the form's select.
type SessionLister interface {
	ListSessions(ctx context.Context) ([]eventmodel.SessionRow, error)
}

var _ SessionLister = agentevent.SessionList(nil)

// WithSessions sets where the card's session select comes from; without it
// the card has no form (nothing to pick).
func (h *Handler) WithSessions(l SessionLister) *Handler {
	h.sessions = l
	return h
}

// RunLookup finds the runs that messages started, by message id.
type RunLookup interface {
	ByMessage(ctx context.Context, ids []bson.ObjectID) (map[bson.ObjectID]*runnermodel.Run, error)
}

// WithRuns lets a message that started a session show how its run went.
func (h *Handler) WithRuns(l RunLookup) *Handler {
	h.runs = l
	return h
}

// RegisterWebRoutes registers the HTML card of the task page.
func (h *Handler) RegisterWebRoutes(r fiber.Router) {
	r.Get("/tasks/:id/scheduled-messages", h.card)
	r.Post("/tasks/:id/scheduled-messages", h.schedule)
	r.Delete("/tasks/:id/scheduled-messages/:rid", h.cancel)
}

// taskID parses the task id from the URL: only a hex id gets into links and
// event names.
func taskID(c fiber.Ctx) (string, error) {
	id, err := bson.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return "", errx.NotFound("task not found")
	}
	return id.Hex(), nil
}

func (h *Handler) card(c fiber.Ctx) error {
	id, err := taskID(c)
	if err != nil {
		return err
	}
	return h.render(c, id)
}

func (h *Handler) schedule(c fiber.Ctx) error {
	id, err := taskID(c)
	if err != nil {
		return err
	}
	// The form's own wording; the RFC 3339 texts are for MCP and the API.
	at, err := reminder.ParseAt(c.FormValue("at"))
	if err != nil || at == nil {
		return errx.Validation("Pick a time.")
	}
	if _, err := h.svc.Create(c.Context(), &reminder.CreateInput{
		TaskID: id, Channel: model.ChannelSession, At: at,
		SessionID: c.FormValue("session_id"), Message: c.FormValue("text"),
		StartIfNone: c.FormValue("start_if_none") == "1",
	}); err != nil {
		if errors.Is(err, reminder.ErrAtNotFuture) {
			return errx.Validation("Pick a time in the future.")
		}
		return err
	}
	return h.render(c, id)
}

// cancel removes a message of this task. The id in the URL is checked
// against the task's own session messages, so the route cannot delete a
// reminder of another task or another channel.
func (h *Handler) cancel(c fiber.Ctx) error {
	id, err := taskID(c)
	if err != nil {
		return err
	}
	list, err := h.svc.ListByTask(c.Context(), id)
	if err != nil {
		return err
	}
	for _, r := range list {
		if r.ID.Hex() == c.Params("rid") && r.Channel == model.ChannelSession {
			if err := h.svc.Delete(c.Context(), r.ID.Hex()); err != nil {
				return err
			}
			return h.render(c, id)
		}
	}
	return reminder.ErrReminderNotFound
}

// render draws the card: the task's session messages, and the sessions that
// can take a message now.
func (h *Handler) render(c fiber.Ctx, taskID string) error {
	list, err := h.svc.ListByTask(c.Context(), taskID)
	if err != nil {
		return err
	}
	var started []bson.ObjectID
	for _, r := range list {
		if r.Channel == model.ChannelSession && r.Started() {
			started = append(started, r.ID)
		}
	}
	var runs map[bson.ObjectID]*runnermodel.Run
	if h.runs != nil && len(started) > 0 {
		if runs, err = h.runs.ByMessage(c.Context(), started); err != nil {
			return err
		}
	}
	card := views.Card{TaskID: taskID}
	for _, r := range list {
		if r.Channel == model.ChannelSession {
			card.Items = append(card.Items, views.NewStartedItem(r, runs[r.ID]))
		}
	}
	if h.sessions != nil {
		rows, err := h.sessions.ListSessions(c.Context())
		if err != nil {
			return err
		}
		now := utc.Now()
		for i := range rows {
			if rows[i].HasLiveChannel(now) {
				card.Sessions = append(card.Sessions, views.SessionOption{ID: rows[i].SessionID, Label: views.SessionLabel(&rows[i].Session)})
			}
		}
	}
	views.UniqueLabels(card.Sessions)
	c.Set("Content-Type", "text/html; charset=utf-8")
	return views.ScheduledCard(card).Render(c.Context(), c)
}
