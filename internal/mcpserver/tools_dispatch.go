// Package mcpserver — tools_dispatch.go: dispatch_to_sessions hands one
// plain-words instruction to the Haiku dispatcher, which picks the sessions
// and queues the messages (internal/dispatch).
package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/v2/bson"

	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/dispatch"
)

// Dispatcher runs one instruction through the model.
type Dispatcher interface {
	// Start limits the dispatch to the sessions of one project; the zero id
	// means all of the owner's sessions.
	Start(ctx context.Context, instruction string, project bson.ObjectID) (*dispatch.Job, error)
	Status(ctx context.Context, id string) (*dispatch.Job, error)
}

// DispatchIn is the dispatch_to_sessions input.
type DispatchIn struct {
	Instruction   string `json:"instruction" jsonschema:"what to tell which sessions, in plain words"`
	ProjectKey    string `json:"project_key,omitempty" jsonschema:"only sessions that work in this project get it; without it the project of the task keys in the instruction, else of your own session"`
	FromSessionID string `json:"from_session_id,omitempty" jsonschema:"your own session id: an instruction that names no project then stays in your session's project"`
}

// DispatchSentView is one message the dispatcher queued.
type DispatchSentView struct {
	SessionID string `json:"session_id"`
	Machine   string `json:"machine,omitempty"`
	TaskKey   string `json:"task_key,omitempty"`
	Text      string `json:"text"`
}

// DispatchOut is the dispatcher's answer and what it sent.
type DispatchOut struct {
	ID    string             `json:"dispatch_id"`
	State string             `json:"state"`
	Reply string             `json:"reply"`
	Sent  []DispatchSentView `json:"sent"`
}

func (s *Server) registerDispatchTool() {
	if s.cfg.Dispatcher == nil {
		return
	}
	addTool(s.mcp, &mcp.Tool{
		Name: "dispatch_to_sessions",
		Description: "Tell your Claude Code sessions something in plain words; a small model (Claude Haiku) picks the matching sessions and queues the messages. " +
			"Only sessions of one project are offered to it: project_key, else the project of the task keys in the instruction, else that of from_session_id. " +
			"Returns a dispatch ID. Use dispatch_status to read the result. Example: {\"instruction\":\"tell whoever works on HERO-2 to run the tests\"}.",
	}, s.dispatchToSessions)
	addTool(s.mcp, &mcp.Tool{Name: "dispatch_status", Description: "Read the state and confirmed session messages for your dispatch ID."}, s.dispatchStatus)
}

func (s *Server) dispatchToSessions(ctx context.Context, _ *mcp.CallToolRequest, in DispatchIn) (*mcp.CallToolResult, DispatchOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksDispatch); err != nil {
		return nil, DispatchOut{}, err
	}
	project, err := s.dispatchScope(ctx, &in)
	if err != nil {
		return nil, DispatchOut{}, err
	}
	job, err := s.cfg.Dispatcher.Start(ctx, in.Instruction, project)
	if err != nil {
		return nil, DispatchOut{}, err
	}
	return nil, dispatchView(job), nil
}

type DispatchStatusIn struct {
	ID string `json:"dispatch_id"`
}

func (s *Server) dispatchStatus(ctx context.Context, _ *mcp.CallToolRequest, in DispatchStatusIn) (*mcp.CallToolResult, DispatchOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksDispatch); err != nil {
		return nil, DispatchOut{}, err
	}
	job, err := s.cfg.Dispatcher.Status(ctx, in.ID)
	if err != nil {
		return nil, DispatchOut{}, err
	}
	return nil, dispatchView(job), nil
}

func dispatchView(job *dispatch.Job) DispatchOut {
	out := DispatchOut{ID: job.ID.Hex(), State: job.State}
	if res := job.Result; res != nil {
		out.Reply = res.Reply
		for _, x := range res.Sent {
			out.Sent = append(out.Sent, DispatchSentView{SessionID: x.SessionID, Machine: x.Machine, TaskKey: x.TaskKey, Text: x.Text})
		}
	}
	return out
}
