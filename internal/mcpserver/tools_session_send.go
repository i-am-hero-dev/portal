// Package mcpserver — tools_session_send.go: send_session_message.
package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/v2/bson"

	tokenmodel "iamhero.dev/internal/apitoken/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// SendSessionMessageIn is the send_session_message input.
type SendSessionMessageIn struct {
	SessionID string `json:"session_id,omitempty" jsonschema:"session id from list_sessions; or leave it out and give to"`
	// To picks the session by machine and name when the id is not known:
	// it must match exactly one open session.
	To   *SessionFilter `json:"to,omitempty" jsonschema:"instead of session_id: machine and/or query that match exactly one open session (several or none is an error listing them)"`
	Text string         `json:"text" jsonschema:"the message, max 4000 characters"`
	// TaskKey says what the message is about; it is not added to the text.
	TaskKey string `json:"task_key,omitempty" jsonschema:"the task the message is about: it is then sent only to a session that works in the task's project"`
	// ProjectKey is for a message about no task; with a task_key the task decides.
	ProjectKey string `json:"project_key,omitempty" jsonschema:"only for a message about no task: the project it is about; it is then sent only to a session that works there. An orchestrator run gives task_key or this"`
	// FromSessionID makes it a session-to-session message: the receiver
	// is told who wrote, and its answer is queued back for this session.
	FromSessionID string `json:"from_session_id,omitempty" jsonschema:"your own session id (as in the iamhero messages you get): the receiving session's answer is then sent back to you as a message. An orchestrator run leaves it out"`
}

// SendSessionMessageOut confirms the queued message.
type SendSessionMessageOut struct {
	MessageID string `json:"message_id"`
	SessionID string `json:"session_id"`
	// Status is "queued": the session sees it on its next hook call;
	// "rate_limited" when a budget refused it (nothing queued).
	Status string `json:"status"`
	// Note, of a message to an orchestrator: when it reads it.
	Note string `json:"note,omitempty"`
	LimitedOut
}

func (s *Server) sendSessionMessage(ctx context.Context, _ *mcp.CallToolRequest, in SendSessionMessageIn) (*mcp.CallToolResult, SendSessionMessageOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksWrite); err != nil {
		return nil, SendSessionMessageOut{}, err
	}
	in.FromSessionID = senderID(ctx, in.FromSessionID)
	var t *taskmodel.Task
	if in.TaskKey != "" {
		var err error
		if t, err = s.cfg.Tasks.GetByKey(ctx, in.TaskKey); err != nil {
			return nil, SendSessionMessageOut{}, err
		}
	}
	projectID, err := s.messageProject(ctx, &in, t)
	if err != nil {
		return nil, SendSessionMessageOut{}, err
	}
	key := in.ProjectKey
	if t != nil {
		key = projectKeyOf(t.Key)
	}
	orch, err := s.findOrchestrator(ctx, &in, key)
	if err != nil {
		return nil, SendSessionMessageOut{}, err
	}
	if orch != nil {
		return s.tellOrchestrator(ctx, &in, t, orch)
	}
	if in.SessionID == "" && in.To != nil {
		if in.SessionID, err = s.resolveSession(ctx, *in.To); err != nil {
			return nil, SendSessionMessageOut{}, err
		}
	}
	if err = s.checkRoleReceiver(ctx, projectID, t, in.SessionID); err != nil {
		return nil, SendSessionMessageOut{}, err
	}
	if err = s.refuseMismatch(ctx, &in, t); err != nil {
		return nil, SendSessionMessageOut{}, err
	}
	return s.queueMessage(ctx, in)
}

// messageProject is the project a message is about: that of its task, else the
// one it names. Zero when it names neither.
func (s *Server) messageProject(ctx context.Context, in *SendSessionMessageIn, t *taskmodel.Task) (bson.ObjectID, error) {
	if t != nil {
		return t.ProjectID, nil
	}
	if in.ProjectKey == "" {
		return bson.ObjectID{}, nil
	}
	p, err := s.projectByKey(ctx, in.ProjectKey)
	if err != nil {
		return bson.ObjectID{}, err
	}
	return p.ID, nil
}

// senderID is the session a message comes from. An orchestrator run has none
// that an answer could reach: its session is in no list and ends with the run.
// So what it names here is dropped, and the message is signed with its key.
func senderID(ctx context.Context, id string) string {
	if isOrchestrator(ctx) {
		return ""
	}
	return id
}

// queueMessage applies the send limits and queues a message whose receiver
// has been checked.
func (s *Server) queueMessage(ctx context.Context, in SendSessionMessageIn) (*mcp.CallToolResult, SendSessionMessageOut, error) { //nolint:gocritic // a copy, like the tool input it comes from
	return s.queueMessageAs(ctx, bson.NewObjectID(), &in, nil)
}

// queueMessageAs is queueMessage with the id that the message gets. valid, when set, is
// asked as the last thing before the message is stored, and once more after that: storing it
// takes a while too. A message that is void by then is taken back while nobody has it.
func (s *Server) queueMessageAs(ctx context.Context, id bson.ObjectID, in *SendSessionMessageIn, valid func(context.Context) error) (*mcp.CallToolResult, SendSessionMessageOut, error) {
	refund, err := s.checkSendLimits(ctx, in.FromSessionID, in.SessionID)
	if res, lim, ok := limitedResult(err); ok {
		return res, SendSessionMessageOut{SessionID: in.SessionID, Status: "rate_limited", LimitedOut: lim}, nil
	}
	if err != nil {
		return nil, SendSessionMessageOut{}, err
	}
	if warning := s.endedWarning(ctx, in.SessionID); warning != "" {
		refund()
		return nil, SendSessionMessageOut{}, errx.Conflict(warning)
	}
	if valid != nil {
		if err = valid(ctx); err != nil {
			refund()
			return nil, SendSessionMessageOut{}, err
		}
	}
	// by "" = the caller's name, so the receiving agent sees who wrote.
	m, err := s.cfg.SessionMessages.SendAs(ctx, id, in.SessionID, in.FromSessionID, in.Text)
	if err != nil {
		// Nothing was queued, so the attempt must not use up a budget.
		refund()
		if valid != nil {
			s.recall(context.WithoutCancel(ctx), id) // it may be stored, only the answer was lost
		}
		return nil, SendSessionMessageOut{}, err
	}
	if valid != nil {
		if err = s.recallVoid(context.WithoutCancel(ctx), id, valid); err != nil {
			refund()
			return nil, SendSessionMessageOut{}, err
		}
	}
	return nil, SendSessionMessageOut{MessageID: m.ID.Hex(), SessionID: m.SessionID, Status: "queued"}, nil
}
