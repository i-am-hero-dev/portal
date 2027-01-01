package mcpserver

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/task/endcause"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// AssignmentEndView is the newest ended assignment of a task.
type AssignmentEndView struct {
	SessionID    string `json:"session_id"`
	SessionName  string `json:"session_name,omitempty"`
	MessageID    string `json:"message_id,omitempty"`
	Step         string `json:"step,omitempty"`
	How          string `json:"how" jsonschema:"claimed, text_settled, refused, declined, silent, withdrawn or expired"`
	AssignedAt   string `json:"assigned_at"`
	EndedAt      string `json:"ended_at"`
	CommentID    string `json:"comment_id,omitempty" jsonschema:"refused: what the session wrote on the task before it refused"`
	Cause        string `json:"cause,omitempty" jsonschema:"what became of the message, for expired: recalled, seen, uncertain, delivered, pending, suppressed, session_ended or never_delivered; for refused only pending"`
	PendingUntil string `json:"pending_until,omitempty" jsonschema:"with pending: the message cannot arrive after it"`
	SessionEnded bool   `json:"session_ended,omitempty" jsonschema:"with uncertain: the session has ended"`
}

// EndedView is one open task whose assignment ended in the last 24 hours.
type EndedView struct {
	TaskKey string            `json:"task_key"`
	Title   string            `json:"title"`
	Status  string            `json:"status"`
	Ended   AssignmentEndView `json:"assignment_ended"`
}

// endView describes the newest end of t, nil when none is known. The message is looked up
// by its id at every read.
func (s *Server) endView(ctx context.Context, t *taskmodel.Task) (*AssignmentEndView, error) {
	now := utc.Now()
	end := t.NewestEnd(now)
	if end == nil {
		return nil, nil
	}
	v := &AssignmentEndView{
		SessionID: end.SessionID, SessionName: end.SessionName, MessageID: end.MessageID, How: end.How,
		AssignedAt: end.AssignedAt.UTC().Format(time.RFC3339), EndedAt: end.EndedAt.UTC().Format(time.RFC3339),
	}
	if end.Settle != nil {
		v.Step = "settle_text"
	}
	if end.Comment != nil {
		v.CommentID = end.Comment.Hex()
	}
	if end.How != taskmodel.EndExpired && end.How != taskmodel.EndRefused || s.cfg.SessionMessages == nil {
		return v, nil
	}
	var msg *agentmsg.Message
	var err error
	if end.MessageID != "" {
		msg, _, err = s.cfg.SessionMessages.MessageStatus(ctx, end.MessageID)
	}
	var known *errx.Error
	if errors.As(err, &known) && known.Kind() == errx.KindNotFound {
		msg = nil // removed, never queued, or past its retention
		// Another member's message is not found either: without the session no cause is told.
		hidden := s.cfg.Sessions != nil && s.findTarget(ctx, nil, end.SessionID) == nil
		if hidden && !end.Recalled && end.SeenAt == nil {
			return v, nil
		}
	} else if err != nil {
		return nil, err
	}
	ended := s.sessionEnded(ctx, end.SessionID)
	cause, until := endcause.Of(end, msg, ended, now)
	if end.How == taskmodel.EndRefused && cause != endcause.Pending {
		return v, nil
	}
	v.Cause, v.SessionEnded = cause, ended && cause == endcause.Uncertain
	if !until.IsZero() {
		v.PendingUntil = until.UTC().Format(time.RFC3339)
	}
	return v, nil
}

// endedViews are the ends of tasks, the newest first.
func (s *Server) endedViews(ctx context.Context, tasks []*taskmodel.Task) ([]EndedView, error) {
	var out []EndedView
	for _, t := range tasks {
		end, err := s.endView(ctx, t)
		if err != nil {
			return nil, err
		}
		if end != nil {
			out = append(out, EndedView{TaskKey: t.Key, Title: t.Title, Status: t.Status, Ended: *end})
		}
	}
	slices.SortStableFunc(out, func(a, b EndedView) int { return strings.Compare(b.Ended.EndedAt, a.Ended.EndedAt) })
	return out, nil
}

// saidByRefuser is the newest comment that the session wrote on t since it got it.
func (s *Server) saidByRefuser(ctx context.Context, t *taskmodel.Task, sessionID string) (*bson.ObjectID, error) {
	if t.Assignment == nil || t.Assignment.SessionID != sessionID || s.cfg.Sessions == nil {
		return nil, nil
	}
	comments, err := s.cfg.Comments.ListByTask(ctx, t.ID.Hex())
	if err != nil {
		return nil, err
	}
	r := s.findTarget(ctx, nil, sessionID)
	var newest *taskmodel.Comment
	for _, c := range comments {
		own := strings.HasSuffix(c.AuthorID, "#"+sessionID) || r != nil && r.Holds(c.AuthorID)
		if own && !c.CreatedAt.Before(t.Assignment.AssignedAt) && (newest == nil || !c.CreatedAt.Before(newest.CreatedAt)) {
			newest = c
		}
	}
	if newest == nil {
		return nil, nil
	}
	return &newest.ID, nil
}

// sessionEnded reports whether the session is known to be over: a turn that ended is not it.
func (s *Server) sessionEnded(ctx context.Context, sessionID string) bool {
	if s.cfg.Sessions == nil {
		return false
	}
	r := s.findTarget(ctx, nil, sessionID)
	return r != nil && r.Closed
}
