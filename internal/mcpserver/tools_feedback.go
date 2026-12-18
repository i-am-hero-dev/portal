// Package mcpserver — tools_feedback.go lets agents report problems with
// iamhero itself (not with the user's tasks) to the owner.
package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/feedback"
	"iamhero.dev/pkg/errx"
)

// FeedbackIn is the send_feedback input.
type FeedbackIn struct {
	Kind    string `json:"kind,omitempty" jsonschema:"bug (default), missing, confusing or idea"`
	Title   string `json:"title" jsonschema:"one line, max 200 characters"`
	Body    string `json:"body,omitempty" jsonschema:"what you tried, what happened, what you expected; exact error text"`
	Tool    string `json:"tool,omitempty" jsonschema:"the tool involved, e.g. update_task"`
	TaskKey string `json:"task_key,omitempty" jsonschema:"task involved, if any"`
}

// FeedbackOut is the send_feedback result.
type FeedbackOut struct {
	FeedbackID string `json:"feedback_id"`
}

func (s *Server) registerFeedbackTools() {
	if s.cfg.Feedback == nil {
		return
	}
	addTool(s.mcp, &mcp.Tool{
		Name: "send_feedback",
		Description: "Report a problem with iamhero itself to its owner: a tool error or odd result (bug), a missing tool or field (missing), " +
			"misleading output or docs (confusing), or a suggestion (idea). Not for the user's tasks — use comment_task for those.",
	}, s.sendFeedback)
	addTool(s.mcp, &mcp.Tool{
		Name: "list_feedback",
		Description: "List feedback about iamhero with its full text, status (open, fixed, need_info, wontfix) and the developers' replies. " +
			"By default only the reports you (this token) sent; status filters them, e.g. {\"status\":\"open\"}. " +
			"Developers (owner email in FEEDBACK_ADMIN_EMAILS, token without an area limit) can pass {\"all\":true} to read every account's reports.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, s.listFeedback)
	addTool(s.mcp, &mcp.Tool{
		Name: "reply_feedback",
		Description: "Developers only: set the status of a feedback report and answer it, e.g. after fixing it: " +
			"{\"feedback_id\":\"6b08…\",\"status\":\"fixed\",\"reply\":\"fixed in a1b2c3d, deployed\"}. The reporter sees the reply in list_feedback.",
	}, s.replyFeedback)
}

// ListFeedbackIn filters list_feedback.
type ListFeedbackIn struct {
	Status string `json:"status,omitempty" jsonschema:"only reports in this status: open, fixed, need_info or wontfix"`
	All    bool   `json:"all,omitempty" jsonschema:"developers only: every account's reports, not just this token's"`
}

// FeedbackView is one report as list_feedback returns it.
type FeedbackView struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Body      string `json:"body,omitempty"`
	Status    string `json:"status"`
	Reply     string `json:"reply,omitempty"`
	RepliedAt string `json:"replied_at,omitempty"`
	Tool      string `json:"tool,omitempty"`
	TaskKey   string `json:"task_key,omitempty"`
	// Page is the web page path the report was sent from (web feedback
	// only); it tells an agent what "here" in the text refers to.
	Page string `json:"page,omitempty"`
	// Reporter and Account are filled for all=true, where reports come
	// from other tokens and accounts.
	Reporter  string `json:"reporter,omitempty"`
	Account   string `json:"account,omitempty"`
	CreatedAt string `json:"created_at"`
}

// ListFeedbackOut is the list_feedback result.
type ListFeedbackOut struct {
	Feedback []FeedbackView `json:"feedback"`
}

func (s *Server) listFeedback(ctx context.Context, _ *mcp.CallToolRequest, in ListFeedbackIn) (*mcp.CallToolResult, ListFeedbackOut, error) {
	if in.Status != "" && !feedback.IsValidStatus(in.Status) {
		return nil, ListFeedbackOut{}, errx.Validation("status must be open, fixed, need_info or wontfix")
	}
	var items []*feedback.Item
	var err error
	if in.All {
		if err = s.requireFeedbackDeveloper(ctx); err != nil {
			return nil, ListFeedbackOut{}, err
		}
		items, err = s.cfg.Feedback.ListAll(ctx)
	} else {
		items, err = s.cfg.Feedback.ListMine(ctx)
	}
	if err != nil {
		return nil, ListFeedbackOut{}, err
	}
	out := ListFeedbackOut{Feedback: []FeedbackView{}}
	for _, it := range items {
		if in.Status != "" && it.State() != in.Status {
			continue
		}
		out.Feedback = append(out.Feedback, feedbackView(it, in.All))
	}
	return nil, out, nil
}

// feedbackView converts a report; who sent it is only shown to developers.
func feedbackView(it *feedback.Item, withSender bool) FeedbackView {
	v := FeedbackView{
		ID: it.ID.Hex(), Kind: it.Kind, Title: it.Title, Body: it.Body, Status: it.State(), Reply: it.Reply,
		Tool: it.Tool, TaskKey: it.TaskKey, Page: it.Page, CreatedAt: it.CreatedAt.UTC().Format(time.RFC3339),
	}
	if it.RepliedAt != nil {
		v.RepliedAt = it.RepliedAt.UTC().Format(time.RFC3339)
	}
	if withSender {
		v.Reporter, v.Account = it.Reporter, it.TenantID
	}
	return v
}

// sendFeedback needs no write scope: a read-only agent should be able to
// say "this tool is broken" too.
func (s *Server) sendFeedback(ctx context.Context, _ *mcp.CallToolRequest, in FeedbackIn) (*mcp.CallToolResult, FeedbackOut, error) { //nolint:gocritic // the MCP SDK passes tool input by value
	it, err := s.cfg.Feedback.Send(ctx, feedback.Input{Kind: in.Kind, Title: in.Title, Body: in.Body, Tool: in.Tool, TaskKey: in.TaskKey})
	if err != nil {
		return nil, FeedbackOut{}, err
	}
	return nil, FeedbackOut{FeedbackID: it.ID.Hex()}, nil
}
