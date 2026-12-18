// Package mcpserver — tools_attachment.go: files reach a task through a
// one-time upload link, not through MCP itself (no base64 blobs in the
// conversation). The agent asks for a link (for a task or a project) and POSTs the file to it.
package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/errx"
)

// UploadURLIn is the attachment_upload_url input.
type UploadURLIn struct {
	TaskKey    string `json:"task_key,omitempty" jsonschema:"task key such as HERO-12; the file belongs to that task"`
	ProjectKey string `json:"project_key,omitempty" jsonschema:"project key such as HERO; the file belongs to the project and is shared by all its tasks (e.g. a meeting transcript). Give exactly one of task_key and project_key"`
}

// UploadURLOut tells the agent where and how to upload.
type UploadURLOut struct {
	UploadURL string `json:"upload_url"`
	ExpiresAt string `json:"expires_at"`
	How       string `json:"how"`
}

func (s *Server) registerAttachmentTools() {
	if s.cfg.Attachments == nil {
		return
	}
	addTool(s.mcp, &mcp.Tool{
		Name: "attachment_upload_url",
		Description: "Get a one-time link to attach a file to a task (max 5 MB): a screenshot (PNG, JPEG, WebP, GIF), " +
			"a text note (.md, .txt, .csv, .json, .yaml — shown on the task, links clickable) or a document (PDF, DOCX, XLSX, PPTX, ODT, ODS, " +
			"HTML pages such as a report or presentation, and .zip archives: kept as a download only, never opened or unpacked). " +
			"Nothing else is accepted — no SVG, no other archive formats. " +
			"A file attached by mistake is removed with delete_attachment. " +
			"Upload with plain HTTP — do not send file bytes through MCP: curl -F file=@notes.md <upload_url>. " +
			"Give task_key for a file of one task, or project_key for a file shared by all tasks of a project (a meeting transcript). " +
			"The link works once and expires in 10 minutes.",
	}, s.attachmentUploadURL)
}

func (s *Server) attachmentUploadURL(ctx context.Context, _ *mcp.CallToolRequest, in UploadURLIn) (*mcp.CallToolResult, UploadURLOut, error) {
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, UploadURLOut{}, err
	}
	if (in.TaskKey == "") == (in.ProjectKey == "") {
		return nil, UploadURLOut{}, errx.Validation("give exactly one of task_key and project_key")
	}
	var (
		token string
		exp   time.Time
		err   error
	)
	if in.ProjectKey != "" {
		// loadProjects is scoped to the token's areas, so a project outside
		// them is "not found".
		idx, ierr := s.loadProjects(ctx)
		if ierr != nil {
			return nil, UploadURLOut{}, ierr
		}
		p := idx.byKey(in.ProjectKey)
		if p == nil {
			return nil, UploadURLOut{}, errx.NotFound("project not found: " + in.ProjectKey)
		}
		token, exp, err = s.cfg.Attachments.NewProjectUploadLink(ctx, p.ID)
	} else {
		t, terr := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
		if terr != nil {
			return nil, UploadURLOut{}, terr
		}
		token, exp, err = s.cfg.Attachments.NewUploadLink(ctx, t.ID)
	}
	if err != nil {
		return nil, UploadURLOut{}, err
	}
	u := s.cfg.BaseURL + "/uploads/" + token
	return nil, UploadURLOut{
		UploadURL: u, ExpiresAt: exp.UTC().Format(time.RFC3339),
		How: "curl -F file=@<file> " + u,
	}, nil
}
