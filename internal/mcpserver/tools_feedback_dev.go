// Package mcpserver — tools_feedback_dev.go holds the developer side of
// feedback over MCP: who may read every account's reports and reply.
package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
)

// errNotDeveloper is the answer for everyone outside the allowlist.
var errNotDeveloper = errx.Forbidden("only iamhero developers can do this (owner email in FEEDBACK_ADMIN_EMAILS)")

// requireFeedbackDeveloper lets through a developer's token without an area
// limit: reports from all accounts are not "work" or "home" data, so a token
// narrowed to some areas does not get them even when its owner is a developer.
func (s *Server) requireFeedbackDeveloper(ctx context.Context) error {
	if s.cfg.Feedback.Developer(ctx) == "" {
		return errNotDeveloper
	}
	if areascope.From(ctx) != nil {
		return errx.Forbidden("this needs a token without an area limit")
	}
	return nil
}

// ReplyFeedbackIn is the reply_feedback input.
type ReplyFeedbackIn struct {
	FeedbackID string `json:"feedback_id" jsonschema:"id from list_feedback"`
	Status     string `json:"status" jsonschema:"open, fixed, need_info or wontfix"`
	Reply      string `json:"reply,omitempty" jsonschema:"answer shown to the reporter, e.g. the fixing commit"`
}

// ReplyFeedbackOut is the reply_feedback result.
type ReplyFeedbackOut struct {
	FeedbackID string `json:"feedback_id"`
	Status     string `json:"status"`
}

// replyFeedback needs a write-scoped developer token: it changes reports of
// other accounts.
func (s *Server) replyFeedback(ctx context.Context, _ *mcp.CallToolRequest, in ReplyFeedbackIn) (*mcp.CallToolResult, ReplyFeedbackOut, error) { //nolint:gocritic // the MCP SDK passes tool input by value
	if err := requireScope(ctx, tokenmodel.ScopeTasksWrite); err != nil {
		return nil, ReplyFeedbackOut{}, err
	}
	if err := s.requireFeedbackDeveloper(ctx); err != nil {
		return nil, ReplyFeedbackOut{}, err
	}
	dev := s.cfg.Feedback.Developer(ctx)
	if err := s.cfg.Feedback.Reply(ctx, in.FeedbackID, in.Status, in.Reply, dev); err != nil {
		return nil, ReplyFeedbackOut{}, err
	}
	return nil, ReplyFeedbackOut{FeedbackID: in.FeedbackID, Status: in.Status}, nil
}
