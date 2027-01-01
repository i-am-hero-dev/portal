// Package mcpserver — tools_scheduled.go: schedule a message to a Claude
// Code session from a task ("tonight, tell this session to run the job"),
// and cancel it. The waiter writes the text into the session's channel at
// the set time, the same queue as send_session_message.
package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/zap"

	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/reminder"
	remindermodel "iamhero.dev/internal/reminder/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// ScheduledMessages is the reminder service as the scheduled-message tools
// use it.
type ScheduledMessages interface {
	Create(ctx context.Context, in *reminder.CreateInput) (*remindermodel.Reminder, error)
	ListByTask(ctx context.Context, taskID string) ([]*remindermodel.Reminder, error)
	Delete(ctx context.Context, id string) error
}

// ScheduledMessageView is one scheduled message in get_task and the tools.
type ScheduledMessageView struct {
	ID          string `json:"id"`
	At          string `json:"at,omitempty" jsonschema:"when it is sent once, RFC 3339 UTC"`
	Cron        string `json:"cron,omitempty" jsonschema:"5-field cron in UTC, for a repeating message"`
	SessionID   string `json:"session_id"`
	SessionName string `json:"session_name,omitempty"`
	Text        string `json:"text"`
	StartIfNone bool   `json:"start_if_none,omitempty" jsonschema:"a new session is started when none is live; only the owner can set it, on the task page"`
	Enabled     bool   `json:"enabled"`
	LastRunAt   string `json:"last_run_at,omitempty"`
	LastStatus  string `json:"last_status,omitempty" jsonschema:"sent, start requested (the run of the task says how it went), or skipped: no live session"`
}

// ScheduleSessionMessageIn is the schedule_session_message input.
type ScheduleSessionMessageIn struct {
	TaskKey   string `json:"task_key" jsonschema:"the task the message belongs to, e.g. HERO-12"`
	SessionID string `json:"session_id" jsonschema:"the session that receives the text: your own session id (it is in the iamhero messages you get) or one from list_sessions"`
	Text      string `json:"text" jsonschema:"what the session reads, max 4000 characters; iamhero adds the task key and title in front"`
	At        string `json:"at,omitempty" jsonschema:"send once at this time, RFC 3339 with a zone, e.g. 2026-12-16T02:00:00+02:00; give at or cron"`
	Cron      string `json:"cron,omitempty" jsonschema:"repeat on this 5-field cron (UTC); give at or cron"`
}

// ScheduleSessionMessageOut confirms the schedule.
type ScheduleSessionMessageOut struct {
	Message ScheduledMessageView `json:"message"`
	// Status is "scheduled".
	Status string `json:"status"`
}

// CancelScheduledMessageIn is the cancel_scheduled_message input.
type CancelScheduledMessageIn struct {
	TaskKey string `json:"task_key" jsonschema:"the task the message belongs to"`
	ID      string `json:"id" jsonschema:"message id from get_task scheduled_messages"`
}

// CancelScheduledMessageOut confirms the cancel.
type CancelScheduledMessageOut struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

func (s *Server) registerScheduledTools() {
	if s.cfg.Scheduled == nil {
		return
	}
	addTool(s.mcp, &mcp.Tool{
		Name: "schedule_session_message",
		Description: "Schedule a message to a Claude Code session: at the set time iamhero writes the text into that session's channel (like send_session_message, later). " +
			"Use it for \"tonight, run the job\": give your own session id and the time. The target is found again when the time comes (same id, else same session name, else same folder and machine, among sessions with a live channel); " +
			"only a session that works in the task's project gets it, now and at that time; if none is live the message is skipped, not queued (last_status \"skipped: no live session\"). One time (at) is the default; cron repeats. " +
			"Example: {\"task_key\":\"HERO-12\",\"session_id\":\"...\",\"at\":\"2026-12-16T02:00:00+02:00\",\"text\":\"run the nightly import and report\"}.",
	}, s.scheduleSessionMessage)
	addTool(s.mcp, &mcp.Tool{
		Name:        "cancel_scheduled_message",
		Description: "Cancel a scheduled session message of a task (ids are in get_task scheduled_messages). Example: {\"task_key\":\"HERO-12\",\"id\":\"...\"}.",
	}, s.cancelScheduledMessage)
}

func (s *Server) scheduleSessionMessage(ctx context.Context, _ *mcp.CallToolRequest, in ScheduleSessionMessageIn) (*mcp.CallToolResult, ScheduleSessionMessageOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksWrite); err != nil {
		return nil, ScheduleSessionMessageOut{}, err
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, ScheduleSessionMessageOut{}, err
	}
	if err = s.refuseMismatch(ctx, &SendSessionMessageIn{SessionID: in.SessionID}, t); err != nil {
		return nil, ScheduleSessionMessageOut{}, err
	}
	at, err := reminder.ParseAt(in.At)
	if err != nil {
		return nil, ScheduleSessionMessageOut{}, err
	}
	r, err := s.cfg.Scheduled.Create(ctx, &reminder.CreateInput{
		TaskID: t.ID.Hex(), Channel: remindermodel.ChannelSession, Cron: in.Cron, At: at,
		SessionID: in.SessionID, Message: in.Text, ProjectOnly: true,
	})
	if err != nil {
		return nil, ScheduleSessionMessageOut{}, err
	}
	return nil, ScheduleSessionMessageOut{Message: scheduledView(r), Status: "scheduled"}, nil
}

func (s *Server) cancelScheduledMessage(ctx context.Context, _ *mcp.CallToolRequest, in CancelScheduledMessageIn) (*mcp.CallToolResult, CancelScheduledMessageOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksWrite); err != nil {
		return nil, CancelScheduledMessageOut{}, err
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, CancelScheduledMessageOut{}, err
	}
	// Only a session message of this very task may be cancelled here: the id
	// alone would let the tool delete any other reminder of the tenant.
	list, err := s.cfg.Scheduled.ListByTask(ctx, t.ID.Hex())
	if err != nil {
		return nil, CancelScheduledMessageOut{}, err
	}
	for _, r := range list {
		if r.ID.Hex() == in.ID && r.Channel == remindermodel.ChannelSession {
			if err := s.cfg.Scheduled.Delete(ctx, in.ID); err != nil {
				return nil, CancelScheduledMessageOut{}, err
			}
			return nil, CancelScheduledMessageOut{ID: in.ID, Status: "cancelled"}, nil
		}
	}
	return nil, CancelScheduledMessageOut{}, errx.NotFound("scheduled message not found on " + t.Key)
}

func scheduledView(r *remindermodel.Reminder) ScheduledMessageView {
	v := ScheduledMessageView{
		ID: r.ID.Hex(), Cron: r.Cron, SessionID: r.SessionID, SessionName: r.SessionName,
		Text: r.Message, StartIfNone: r.StartIfNone, Enabled: r.Enabled, LastStatus: r.LastStatus,
	}
	if r.At != nil {
		v.At = r.At.UTC().Format(time.RFC3339)
	}
	if r.LastRunAt != nil {
		v.LastRunAt = r.LastRunAt.UTC().Format(time.RFC3339)
	}
	return v
}

// scheduledMessagesView lists the task's session messages for get_task; a
// store error is logged and leaves the list empty so get_task still answers.
func (s *Server) scheduledMessagesView(ctx context.Context, t *taskmodel.Task) []ScheduledMessageView {
	if s.cfg.Scheduled == nil {
		return nil
	}
	list, err := s.cfg.Scheduled.ListByTask(ctx, t.ID.Hex())
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("list scheduled messages", zap.String("task", t.Key), zap.Error(err))
		return nil
	}
	var out []ScheduledMessageView
	for _, r := range list {
		if r.Channel == remindermodel.ChannelSession {
			out = append(out, scheduledView(r))
		}
	}
	return out
}
