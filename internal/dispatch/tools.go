package dispatch

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	anthropicsdk "github.com/anthropics/anthropic-sdk-go"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// tools are the model's only abilities. Same order every call (cache prefix).
func tools() []anthropicsdk.ToolUnionParam {
	list := anthropicsdk.ToolParam{
		Name:        "list_sessions",
		Description: anthropicsdk.String("List the owner's Claude Code sessions of the last 7 days: id, state (active/paused/idle), machine, folder, branch, task key, last activity, and can_receive: whether the session has an iamhero channel (only those can be sent a message)."),
		InputSchema: anthropicsdk.ToolInputSchemaParam{Properties: map[string]any{}},
	}
	send := anthropicsdk.ToolParam{
		Name:        "send_session_message",
		Description: anthropicsdk.String("Queue a message for one session; the agent there sees it within seconds. Refused for a session whose can_receive is false."),
		InputSchema: anthropicsdk.ToolInputSchemaParam{
			Properties: map[string]any{
				"session_id": map[string]any{"type": "string", "description": "id from list_sessions"},
				"text":       map[string]any{"type": "string", "description": "the message to the agent"},
			},
			Required: []string{"session_id", "text"},
		},
	}
	return []anthropicsdk.ToolUnionParam{{OfTool: &list}, {OfTool: &send}}
}

// sessionLine is one session as the model reads it.
type sessionLine struct {
	ID      string `json:"session_id"`
	State   string `json:"state"`
	Machine string `json:"machine,omitempty"`
	Folder  string `json:"folder,omitempty"`
	Branch  string `json:"branch,omitempty"`
	TaskKey string `json:"task_key,omitempty"`
	LastAt  string `json:"last_at"`
	// CanReceive is false for a session without a live channel: a message
	// to it is refused until it is restarted with the channel.
	CanReceive bool `json:"can_receive"`
}

// call runs one tool and returns its result text and whether it failed. A
// failure goes back to the model as an error result, never up to the owner,
// so the model can explain it.
func (r *run) call(ctx context.Context, name, raw string) (string, bool) {
	switch name {
	case "list_sessions":
		return r.list(ctx)
	case "send_session_message":
		var in struct {
			SessionID string `json:"session_id"`
			Text      string `json:"text"`
		}
		if err := json.Unmarshal([]byte(raw), &in); err != nil {
			return "invalid input: " + err.Error(), true
		}
		return r.send(ctx, in.SessionID, in.Text)
	}
	return "unknown tool " + name, true
}

// inScope reports whether the dispatch may reach the session. Rules that could
// not be read put no session in a project, so a limited dispatch reaches none.
func (r *run) inScope(x *model.SessionRow) bool {
	return r.project.IsZero() || model.InProject(x.Projects, r.project)
}

func (r *run) list(ctx context.Context) (string, bool) {
	rows, err := r.svc.cfg.Sessions.ListSessions(ctx)
	if err != nil {
		logctx.L(ctx, r.svc.cfg.Logger).Warn("dispatch: list sessions", zap.Error(err))
		return "could not list sessions", true
	}
	now := utc.Now()
	out := make([]sessionLine, 0, len(rows))
	for i := range rows {
		x := &rows[i]
		if !r.inScope(x) {
			continue
		}
		out = append(out, sessionLine{
			ID: x.SessionID, State: string(x.State), Machine: x.Machine, Folder: x.Cwd,
			Branch: x.GitBranch, TaskKey: x.TaskKey, LastAt: x.LastEventAt.UTC().Format(time.RFC3339), CanReceive: x.HasLiveChannel(now),
		})
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "could not encode sessions", true
	}
	return string(b), false
}

func (r *run) send(ctx context.Context, sessionID, text string) (string, bool) {
	if r.sends >= maxSends {
		return "limit reached: at most 5 messages per instruction", true
	}
	row, err := r.svc.cfg.Sessions.GetSession(ctx, strings.TrimSpace(sessionID))
	if err != nil {
		return "no such session: " + sessionID, true
	}
	if !r.inScope(row) {
		return "not sent: the session works in another project", true
	}
	if why := row.Undeliverable(utc.Now()); why != "" {
		return "not sent: " + agentmsg.UndeliverableError(row.SessionID, why).Error(), true
	}
	if _, planning := r.svc.cfg.Sender.(proposalSender); planning && !row.HasLiveChannel(utc.Now()) {
		return "not sent: the session has no live channel", true
	}
	m, err := r.svc.cfg.Sender.SendToSession(ctx, row.SessionID, text, SenderName)
	if err != nil {
		return "not sent: " + err.Error(), true
	}
	r.sends++
	r.res.Sent = append(r.res.Sent, Sent{SessionID: m.SessionID, Machine: row.Machine, TaskKey: row.TaskKey, Text: m.Text})
	return "queued", false
}
