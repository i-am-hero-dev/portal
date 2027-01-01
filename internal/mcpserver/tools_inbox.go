// Package mcpserver — tools_inbox.go lets agents use the GTD inbox: drop
// things they notice into it, and process items into tasks.
package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/inbox"
	"iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/errx"
)

// InboxItemView is an inbox item as tools return it.
type InboxItemView struct {
	ID        string `json:"id"`
	Content   string `json:"content"`
	Source    string `json:"source"`
	CreatedAt string `json:"created_at"`
	// Suggestion is the inbox triage's proposal (HERO-315): project, title,
	// tags, type, someday, a possible duplicate and why. Checked against the
	// user's projects and tasks; absent when there is none.
	Suggestion *model.Triage `json:"suggestion,omitempty"`
}

// AddToInboxIn is the add_to_inbox input.
type AddToInboxIn struct {
	Content string `json:"content" jsonschema:"what to capture; first line becomes the task title when processed"`
}

// ListInboxOut is the list_inbox result.
type ListInboxOut struct {
	Items []InboxItemView `json:"items"`
}

// ProcessInboxIn is the process_inbox_item input.
type ProcessInboxIn struct {
	ItemID      string   `json:"item_id" jsonschema:"id from list_inbox"`
	ProjectKey  string   `json:"project_key" jsonschema:"project to create the task in"`
	Title       string   `json:"title,omitempty" jsonschema:"task title; defaults to the item's first line"`
	DeferUntil  string   `json:"defer_until,omitempty"`
	DeferReason string   `json:"defer_reason,omitempty" jsonschema:"with defer_until: what the task waits for, max 200 characters"`
	DueAt       string   `json:"due_at,omitempty"`
	Flagged     bool     `json:"flagged,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	// Someday files the item as an idea, not a commitment (HERO-147).
	Someday bool `json:"someday,omitempty" jsonschema:"file it as a someday/maybe idea instead of a todo"`
}

func (s *Server) registerInboxTools() {
	if s.cfg.Inbox == nil {
		return
	}
	addTool(s.mcp, &mcp.Tool{Name: "add_to_inbox", Description: "Capture something into the user's inbox to decide on later, when it is unclear which project it belongs to. The first line becomes the title. Example: {\"content\":\"Look into flaky profile test\\nseen on CI twice\"}."}, s.addToInbox)
	addTool(s.mcp, &mcp.Tool{Name: "list_inbox", Description: "List unprocessed inbox items, each with a suggestion (project, title, tags, type, possible duplicate) when the inbox triage made one.", Annotations: readOnly}, s.listInbox)
	addTool(s.mcp, &mcp.Tool{Name: "process_inbox_item", Description: "Turn an inbox item into a task in a project. Example: {\"item_id\":\"<id from list_inbox>\",\"project_key\":\"HERO\"}."}, s.processInbox)
}

func itemView(t *model.Thought) InboxItemView {
	v := InboxItemView{ID: t.ID.Hex(), Content: t.Content, Source: string(t.Source), CreatedAt: t.CreatedAt.Format("2006-01-02T15:04:05Z")}
	if t.Triage.Useful() {
		v.Suggestion = t.Triage
	}
	return v
}

func (s *Server) addToInbox(ctx context.Context, _ *mcp.CallToolRequest, in AddToInboxIn) (*mcp.CallToolResult, InboxItemView, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksWrite); err != nil {
		return nil, InboxItemView{}, err
	}
	item, err := s.cfg.Inbox.Capture(ctx, in.Content, model.SourceMCP)
	if err != nil {
		return nil, InboxItemView{}, err
	}
	return nil, itemView(item), nil
}

func (s *Server) listInbox(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, ListInboxOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksRead); err != nil {
		return nil, ListInboxOut{}, err
	}
	items, err := s.cfg.Inbox.List(ctx)
	if err != nil {
		return nil, ListInboxOut{}, err
	}
	out := ListInboxOut{Items: make([]InboxItemView, 0, len(items))}
	for _, it := range items {
		out.Items = append(out.Items, itemView(it))
	}
	return nil, out, nil
}

func (s *Server) processInbox(ctx context.Context, _ *mcp.CallToolRequest, in ProcessInboxIn) (*mcp.CallToolResult, TaskOut, error) { //nolint:gocritic // the MCP SDK passes tool input by value
	if err := requireScope(ctx, tokenmodel.ScopeTasksWrite); err != nil {
		return nil, TaskOut{}, err
	}
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return nil, TaskOut{}, err
	}
	p := idx.byKey(in.ProjectKey)
	if p == nil {
		return nil, TaskOut{}, errx.NotFound("project not found: " + in.ProjectKey)
	}
	t, err := s.cfg.Inbox.Process(ctx, in.ItemID, &inbox.ProcessInput{
		ProjectID: p.ID.Hex(), Title: in.Title, DeferUntil: in.DeferUntil, DeferReason: in.DeferReason, DueAt: in.DueAt, Flagged: in.Flagged, Tags: in.Tags,
		Someday: in.Someday,
	})
	if err != nil {
		return nil, TaskOut{}, err
	}
	return s.taskOut(ctx, t.Key)
}
