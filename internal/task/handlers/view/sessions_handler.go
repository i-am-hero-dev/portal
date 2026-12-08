// Package view — sessions_handler.go serves the Sessions tab of the task
// sheet: the Claude Code sessions that worked on the task and, lazily, the
// turns of each (internal/agentevent transcripts).
package view

import (
	"context"
	"regexp"
	"strconv"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	evmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/markdown"
	"iamhero.dev/pkg/utc"
)

// turnsPageSize is how many turns one request loads.
const turnsPageSize = 50

// sessionIDRe is what a Claude Code session id looks like (a UUID); anything
// else is refused before it reaches a URL or a query.
var sessionIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// WithTranscripts enables the Sessions tab. Without it (tests, a hub without
// hooks) the tab is simply absent.
func WithTranscripts(r agentevent.TranscriptReader) CommentOption {
	return func(h *CommentHandler) { h.transcripts = r }
}

// addSessions fills the Sessions tab data. A read failure is logged and the
// tab stays hidden: a missing hint must not break the task page.
func (h *CommentHandler) addSessions(ctx context.Context, t *model.Task, data *views.SheetData) {
	if h.transcripts == nil {
		return
	}
	list, err := h.transcripts.SessionsForTask(ctx, t.ID)
	if err != nil {
		h.log.Warn("task sessions unavailable", zap.String("taskID", t.ID.Hex()), zap.Error(err))
		return
	}
	now := utc.Now()
	data.Sessions = views.BuildSessions(t.ID.Hex(), list, now)
	// The sessions of the subtasks join the list, each marked with its key
	// (HERO-248). One lookup per subtask: SessionsForTask is per task and a
	// task has a handful of subtasks; capped so a huge epic stays cheap.
	subs, err := h.taskSvc.ListSubtasks(ctx, t.ID.Hex())
	if err != nil {
		h.log.Warn("subtasks unavailable for sessions", zap.String("taskID", t.ID.Hex()), zap.Error(err))
		return
	}
	for i, st := range subs {
		if i >= maxSubtaskSessions {
			break
		}
		sl, serr := h.transcripts.SessionsForTask(ctx, st.ID)
		if serr != nil {
			h.log.Warn("subtask sessions unavailable", zap.String("taskID", st.ID.Hex()), zap.Error(serr))
			continue
		}
		data.Sessions = append(data.Sessions, views.SubSessions(st.ID.Hex(), st.Key, sl, now)...)
	}
}

// maxSubtaskSessions bounds how many subtasks add their sessions to a task.
const maxSubtaskSessions = 30

// sessionTurns renders one page of a session's transcript: the task's share
// by default, the whole session with ?whole=1; ?offset= pages.
func (h *CommentHandler) sessionTurns(c fiber.Ctx) error {
	if h.transcripts == nil {
		return errx.NotFound("session transcripts are not enabled")
	}
	t, err := h.taskSvc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	sid := c.Params("sid")
	if !sessionIDRe.MatchString(sid) {
		return errx.Validation("invalid session id")
	}
	offset, err := strconv.Atoi(c.Query("offset", "0"))
	if err != nil || offset < 0 {
		return errx.Validation("offset must be a non-negative number")
	}
	whole := c.Query("whole") == "1"
	page, err := h.transcripts.Turns(c.Context(), &evmodel.TurnsQuery{
		SessionID: sid, TaskID: &t.ID, Whole: whole, Offset: offset, Limit: turnsPageSize,
	})
	if err != nil {
		return err
	}
	return renderTempl(c, views.TurnList(views.BuildTurns(t.ID.Hex(), page, whole, h.renderTurn)))
}

// renderTurn converts a prompt or an answer to sanitized HTML; "" means the
// view shows the escaped text instead.
func (h *CommentHandler) renderTurn(text string) string {
	out, err := markdown.RenderToHTML(text)
	if err != nil {
		h.log.Debug("markdown render failed", zap.Error(err))
		return ""
	}
	return string(out)
}
