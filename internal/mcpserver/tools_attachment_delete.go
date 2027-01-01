// Package mcpserver — tools_attachment_delete.go: an agent removes a file it
// attached by mistake (HERO-310). Before this, a wrong upload could only be
// removed by the owner in the web UI.
package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/zap"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/logctx"
)

// DeleteAttachmentIn is the delete_attachment input.
type DeleteAttachmentIn struct {
	AttachmentID string `json:"attachment_id" jsonschema:"id from get_task attachments or project_files"`
}

// DeleteAttachmentOut confirms which file is gone.
type DeleteAttachmentOut struct {
	Deleted string `json:"deleted"`
	Name    string `json:"name"`
}

// destructive marks a tool whose effect cannot be undone, so MCP clients
// may ask the user before calling it.
var destructive = &mcp.ToolAnnotations{DestructiveHint: func() *bool { b := true; return &b }()}

func (s *Server) registerAttachmentDeleteTool() {
	if s.cfg.Attachments == nil {
		return
	}
	addTool(s.mcp, &mcp.Tool{
		Name: "delete_attachment",
		Description: "Delete a file attached to a task or its project, e.g. one uploaded by mistake: {\"attachment_id\":\"6b11...\"} " +
			"(ids are in get_task attachments / project_files). The file is gone for everyone; there is no undo.",
		Annotations: destructive,
	}, s.deleteAttachment)
}

func (s *Server) deleteAttachment(ctx context.Context, _ *mcp.CallToolRequest, in DeleteAttachmentIn) (*mcp.CallToolResult, DeleteAttachmentOut, error) {
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, DeleteAttachmentOut{}, err
	}
	a, err := s.cfg.Attachments.Get(ctx, in.AttachmentID)
	if err != nil {
		return nil, DeleteAttachmentOut{}, err
	}
	// Same visibility as downloading: the token's areas, and for a run token
	// only its own task tree. A file the token cannot see is "not found".
	if err = s.canSeeAttachment(ctx, a); err != nil {
		return nil, DeleteAttachmentOut{}, err
	}
	if err = s.runCanSeeAttachment(ctx, a); err != nil {
		return nil, DeleteAttachmentOut{}, err
	}
	if _, err = s.cfg.Attachments.Delete(ctx, a.ID.Hex()); err != nil {
		return nil, DeleteAttachmentOut{}, err
	}
	// The owner may want to know an agent removed a file; there is no audit
	// trail for attachments yet, so the log line is the record.
	tokenID := ""
	if tok := tokenhandlers.TokenFromContext(ctx); tok != nil {
		tokenID = tok.ID.Hex()
	}
	logctx.L(ctx, s.cfg.Logger).Info("attachment deleted via MCP",
		zap.String("attachment", a.ID.Hex()), zap.String("name", a.Name), zap.String("token", tokenID))
	return nil, DeleteAttachmentOut{Deleted: a.ID.Hex(), Name: a.Name}, nil
}
