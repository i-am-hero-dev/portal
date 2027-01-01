package handlers

import (
	"context"
	"regexp"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/views"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/dispatch"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
)

// historyPerSession is how many messages an opened session shows.
const historyPerSession = 5

// sessionIDRe is the shape of a Claude Code session id (a UUID today); the
// id arrives in the URL, so anything else is refused before it reaches Mongo.
var sessionIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,200}$`)

// SessionMessenger queues direct messages for sessions (the agent inbox).
type SessionMessenger interface {
	SendToSession(ctx context.Context, sessionID, text, by string) (*agentmsg.Message, error)
	SessionHistories(ctx context.Context, sessionIDs []string, limit int) (map[string][]agentmsg.Message, error)
}

// AllSessionsHandler serves /sessions: the tenant's connected sessions and a
// way to send each a message.
type AllSessionsHandler struct {
	list  agentevent.SessionList
	board agentevent.SessionBoard
	msgs  SessionMessenger
	// dispatcher is optional: without it the Dispatch box is not shown.
	dispatcher dispatch.JobService
	// stuck is optional: without it stuck rows have no action buttons.
	stuck StuckActions
	// weeks is optional: without it the weekly counts are not shown.
	weeks RunnerWeeks
	// projects and folders are optional: without them a session in no
	// project has no "add this folder" form.
	projects ProjectLister
	folders  FolderRules
}

// RunnerWeeks reads the stored weekly counts of runner-hosted sessions,
// newest week first; none = the tenant had no such session lately.
type RunnerWeeks interface {
	Weeks(ctx context.Context) ([]runnermodel.WeekCount, error)
}

// WithRunnerWeeks shows the weekly counts under the list.
func (h *AllSessionsHandler) WithRunnerWeeks(w RunnerWeeks) *AllSessionsHandler {
	h.weeks = w
	return h
}

// WithDispatcher turns on the Dispatch box and POST /sessions/dispatch.
func (h *AllSessionsHandler) WithDispatcher(d dispatch.JobService) *AllSessionsHandler {
	h.dispatcher = d
	return h
}

// NewAllSessions creates the handler.
func NewAllSessions(list agentevent.SessionList, board agentevent.SessionBoard, msgs SessionMessenger) *AllSessionsHandler {
	return &AllSessionsHandler{list: list, board: board, msgs: msgs}
}

// RegisterRoutes registers the page on the protected group.
func (h *AllSessionsHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/sessions", h.page)
	r.Post("/sessions/dispatch", h.dispatch)
	r.Get("/sessions/dispatch/:dispatchID", h.dispatchStatus)
	r.Get("/sessions/runs/:runID/detail", h.hostedDetail)
	r.Get("/sessions/:sid/detail", h.detail)
	r.Post("/sessions/:sid/messages", h.send)
	r.Post("/sessions/:sid/title", h.title)
	r.Post("/sessions/:sid/project", h.addFolder)
	r.Post("/sessions/:sid/stuck/nudge", h.nudge)
	r.Post("/sessions/:sid/stuck/release", h.releaseStuck)
}

// title sets the owner's name for a session (empty = back to Claude Code's
// name) and answers with the refreshed details.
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
	return h.answer(c, sid, nil)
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
	return h.answer(c, sid, nil)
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
