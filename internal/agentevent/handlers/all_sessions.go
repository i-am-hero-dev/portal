package handlers

import (
	"context"
	"regexp"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/views"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/dispatch"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// historyPerSession is how many sent messages a row shows.
const historyPerSession = 5

// sessionIDRe is the shape of a Claude Code session id (a UUID today); the
// id arrives in the URL, so anything else is refused before it reaches Mongo.
var sessionIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,200}$`)

// SessionMessenger queues direct messages for sessions (the agent inbox).
type SessionMessenger interface {
	SendToSession(ctx context.Context, sessionID, text, by string) (*agentmsg.Message, error)
	SessionHistory(ctx context.Context, sessionID string, limit int) ([]agentmsg.Message, error)
}

// AllSessionsHandler serves /sessions: the tenant's connected sessions and a
// way to send each a message.
type AllSessionsHandler struct {
	list agentevent.SessionList
	msgs SessionMessenger
	// dispatcher is optional: without it the Dispatch box is not shown.
	dispatcher Dispatcher
}

// Dispatcher runs one plain-words instruction through the model.
type Dispatcher interface {
	Dispatch(ctx context.Context, instruction string) (*dispatch.Result, error)
}

// WithDispatcher turns on the Dispatch box and POST /sessions/dispatch.
func (h *AllSessionsHandler) WithDispatcher(d Dispatcher) *AllSessionsHandler {
	h.dispatcher = d
	return h
}

// NewAllSessions creates the handler.
func NewAllSessions(list agentevent.SessionList, msgs SessionMessenger) *AllSessionsHandler {
	return &AllSessionsHandler{list: list, msgs: msgs}
}

// RegisterRoutes registers the page on the protected group.
func (h *AllSessionsHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/sessions", h.page)
	r.Post("/sessions/dispatch", h.dispatch)
	r.Post("/sessions/:sid/messages", h.send)
	r.Post("/sessions/:sid/title", h.title)
}

// title sets the owner's name for a session (empty = back to Claude Code's
// name) and answers with the refreshed list.
func (h *AllSessionsHandler) title(c fiber.Ctx) error {
	sid := c.Params("sid")
	if !sessionIDRe.MatchString(sid) {
		return errx.Validation("invalid session id")
	}
	title := c.FormValue("title")
	if c.FormValue("reset") != "" {
		title = ""
	}
	if err := h.list.SetTitle(c.Context(), sid, title); err != nil {
		return err
	}
	return h.page(c)
}

// dispatch answers with the Dispatch box (reply + what was sent) and tells
// the list to refresh, so the queued messages show up there too.
func (h *AllSessionsHandler) dispatch(c fiber.Ctx) error {
	if h.dispatcher == nil {
		return errx.NotFound("the dispatcher is not configured")
	}
	res, err := h.dispatcher.Dispatch(c.Context(), c.FormValue("instruction"))
	if err != nil {
		return err
	}
	v := views.DispatchView{Reply: res.Reply}
	for _, x := range res.Sent {
		v.Sent = append(v.Sent, views.DispatchSent{SessionID: x.SessionID, Machine: x.Machine, TaskKey: x.TaskKey, Text: x.Text})
	}
	if len(res.Sent) > 0 {
		c.Set("HX-Trigger", "sessions-sent")
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	return views.DispatchPanel(v).Render(c.Context(), c.Response().BodyWriter())
}

func (h *AllSessionsHandler) page(c fiber.Ctx) error {
	v, err := h.view(c.Context())
	if err != nil {
		return err
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	return views.AllSessionsPage(v).Render(c.Context(), c.Response().BodyWriter())
}

func (h *AllSessionsHandler) send(c fiber.Ctx) error {
	sid := c.Params("sid")
	if !sessionIDRe.MatchString(sid) {
		return errx.Validation("invalid session id")
	}
	// by "" = the caller: "the owner" for a person logged in to the web UI.
	if _, err := h.msgs.SendToSession(c.Context(), sid, c.FormValue("text"), ""); err != nil {
		return err
	}
	return h.page(c)
}

func (h *AllSessionsHandler) view(ctx context.Context) (views.AllSessionsView, error) {
	rows, err := h.list.ListSessions(ctx)
	if err != nil {
		return views.AllSessionsView{}, err
	}
	v := views.AllSessionsView{Now: utc.Now(), Dispatch: h.dispatcher != nil, Rows: make([]views.AllSessionRow, 0, len(rows))}
	for i := range rows {
		// One indexed query per row (at most MaxRecentSessions): idle rows
		// too, so a message sent to an idle session is visibly "waiting".
		hist, err := h.msgs.SessionHistory(ctx, rows[i].SessionID, historyPerSession)
		if err != nil {
			return views.AllSessionsView{}, err
		}
		v.Rows = append(v.Rows, views.AllSessionRow{SessionRow: rows[i], Messages: sentMessages(hist)})
	}
	return v, nil
}

func sentMessages(in []agentmsg.Message) []views.SentMessage {
	out := make([]views.SentMessage, 0, len(in))
	for i := range in {
		out = append(out, views.SentMessage{
			Text: in[i].Text, By: in[i].By, CreatedAt: in[i].CreatedAt,
			Delivered: in[i].DeliveredAt, Via: in[i].DeliveredVia,
			Seen: in[i].SeenAt, Uncertain: in[i].UncertainAt,
			Reply: in[i].Kind == agentmsg.KindReply,
		})
	}
	return out
}
