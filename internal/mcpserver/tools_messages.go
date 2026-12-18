// Package mcpserver — tools_messages.go implements my_messages: the MCP
// channel of the agent inbox (HERO-92) for agents without hooks.
package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/apitoken/model"
)

// AgentMessages is the agent inbox as the MCP tools use it.
type AgentMessages interface {
	// ForCaller returns pending messages of the caller's claimed tasks (or
	// of taskKey) and marks them delivered via the channel.
	ForCaller(ctx context.Context, taskKey, via string) ([]agentmsg.Message, error)
	// AckForCaller acks the caller's pending messages (only ids if given).
	AckForCaller(ctx context.Context, taskKey string, ids []string) (int, error)
}

// viaMCP is the channel name stored on delivered messages.
const viaMCP = "mcp"

// MyMessagesIn is the my_messages input.
type MyMessagesIn struct {
	TaskKey string `json:"task_key,omitempty" jsonschema:"only this task (default: every task you hold a claim on)"`
	// Ack confirms the returned messages in the same call, so they are not
	// returned again.
	Ack bool `json:"ack,omitempty" jsonschema:"true: mark the returned messages as read"`
	// AckIDs acks exactly these messages instead (from an earlier call).
	AckIDs []string `json:"ack_ids,omitempty" jsonschema:"message ids to mark as read"`
}

// MessageOut is one inbox message.
type MessageOut struct {
	ID      string `json:"id"`
	TaskKey string `json:"task_key"`
	// Kind is comment, attachment, link, status or pause.
	Kind string `json:"kind"`
	Text string `json:"text"`
	By   string `json:"by"`
	At   string `json:"at"`
	// Line is the message as one sentence.
	Line string `json:"line"`
}

// MyMessagesOut is the my_messages result.
type MyMessagesOut struct {
	Messages []MessageOut `json:"messages"`
	// Acked is how many messages this call marked as read.
	Acked int `json:"acked"`
}

func (s *Server) registerMessageTools() {
	if s.cfg.Messages == nil {
		return
	}
	addTool(s.mcp, &mcp.Tool{Name: "my_messages", Description: "Messages from the owner about the tasks you hold a claim on: comments, files, links, status changes. A message of kind \"pause\" means STOP working on that task and ask the owner. Call it after each step and before handing over. Example: {\"ack\":true} (read and mark as read) or {\"task_key\":\"HERO-12\"}."}, s.myMessages)
}

func (s *Server) myMessages(ctx context.Context, _ *mcp.CallToolRequest, in MyMessagesIn) (*mcp.CallToolResult, MyMessagesOut, error) {
	if err := requireScope(ctx, model.ScopeTasksRead); err != nil {
		return nil, MyMessagesOut{}, err
	}
	out := MyMessagesOut{Messages: []MessageOut{}}
	if len(in.AckIDs) > 0 {
		n, err := s.cfg.Messages.AckForCaller(ctx, in.TaskKey, in.AckIDs)
		if err != nil {
			return nil, MyMessagesOut{}, err
		}
		out.Acked = n
	}
	msgs, err := s.cfg.Messages.ForCaller(ctx, in.TaskKey, viaMCP)
	if err != nil {
		return nil, MyMessagesOut{}, err
	}
	ids := make([]string, 0, len(msgs))
	for i := range msgs {
		m := &msgs[i]
		ids = append(ids, m.ID.Hex())
		out.Messages = append(out.Messages, MessageOut{
			ID: m.ID.Hex(), TaskKey: m.TaskKey, Kind: m.Kind, Text: m.Text, By: m.By,
			At: m.CreatedAt.UTC().Format(time.RFC3339), Line: m.Line(),
		})
	}
	if in.Ack && len(ids) > 0 {
		n, err := s.cfg.Messages.AckForCaller(ctx, in.TaskKey, ids)
		if err != nil {
			return nil, MyMessagesOut{}, err
		}
		out.Acked += n
	}
	return nil, out, nil
}
