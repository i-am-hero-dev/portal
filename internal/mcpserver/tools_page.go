// Package mcpserver — tools_page.go: an agent publishes an HTML page to a
// task through a one-time upload link, like attachment_upload_url. The page
// is untrusted code: it is served from another domain inside a sandbox.
package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
)

// PageUploadURLIn is the page_upload_url input.
type PageUploadURLIn struct {
	TaskKey string `json:"task_key" jsonschema:"task key such as HERO-12; the page is published to that task"`
	Title   string `json:"title,omitempty" jsonschema:"short title shown on the task page (max 120 characters); defaults to the file name"`
}

func (s *Server) registerPageTools() {
	if s.cfg.Pages == nil || s.cfg.PagesBaseURL == "" {
		return
	}
	addTool(s.mcp, &mcp.Tool{
		Name: "page_upload_url",
		Description: "Get a one-time link to publish an interactive HTML page to a task: a gallery to choose from, a list of lines with answer fields. " +
			"The page is ONE self-contained .html file (UTF-8, max 15 MB, images and fonts inlined as data: URLs). " +
			"It is untrusted code and runs in a sandbox on another domain: no network requests, no external scripts, images or fonts, no forms, no eval, no cookies or storage, no top-level navigation. " +
			"The owner opens it from the task page; to collect answers give inputs a data-field id and add the bridge snippet from guide topic pages, then read them with get_page_answers. Anyone who has the returned url can read the page: never put secrets in it. " +
			"Upload with plain HTTP, never through MCP: curl -F file=@page.html <upload_url>. The answer carries page_id and url. " +
			"The link works once and expires in 10 minutes. A task holds at most 20 pages, and pages plus files must fit the plan storage cap.",
	}, s.pageUploadURL)
	addTool(s.mcp, &mcp.Tool{
		Name: "public_page_upload_url",
		Description: "Get a one-time link to publish a public page: one self-contained HTML file to share with people outside the account (a presentation, a demo), tied to no task. " +
			"Same rules and limits as page_upload_url (ONE .html file, UTF-8, max 15 MB, everything inlined, runs sandboxed, no network, no answers). Visitors are warned by the strip, but write nothing that asks them for passwords or personal data. " +
			"The returned url (/p/<slug>, on the public pages domain; always use the url as returned) opens for anyone who has it, without sign-in, and shows the page under a fixed one-line strip of ours (made with iamhero, never enter passwords), with no task, author or account name. Never put secrets or private task text in it. " +
			"Upload with plain HTTP: curl -F file=@page.html <upload_url>. The owner sees and unpublishes public pages in Settings → Pages. An account holds at most 50.",
	}, s.publicPageUploadURL)
}

// PublicPageUploadURLIn is the public_page_upload_url input.
type PublicPageUploadURLIn struct {
	Title string `json:"title,omitempty" jsonschema:"short title of the page (max 120 characters), shown on the owner's list and as the browser tab title; defaults to the file name"`
}

func (s *Server) publicPageUploadURL(ctx context.Context, _ *mcp.CallToolRequest, in PublicPageUploadURLIn) (*mcp.CallToolResult, UploadURLOut, error) {
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, UploadURLOut{}, err
	}
	// Public pages belong to the whole account, outside every area: a token
	// limited to areas would publish into a list it cannot see or clean up.
	if areascope.From(ctx) != nil {
		return nil, UploadURLOut{}, errx.Forbidden("a token limited to areas cannot publish public pages")
	}
	token, exp, err := s.cfg.Pages.NewPublicUploadLink(ctx, in.Title)
	if err != nil {
		return nil, UploadURLOut{}, err
	}
	u := s.cfg.BaseURL + "/page-uploads/" + token
	return nil, UploadURLOut{
		UploadURL: u, ExpiresAt: exp.UTC().Format(time.RFC3339),
		How: "curl -F file=@<page.html> " + u,
	}, nil
}

func (s *Server) pageUploadURL(ctx context.Context, _ *mcp.CallToolRequest, in PageUploadURLIn) (*mcp.CallToolResult, UploadURLOut, error) {
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, UploadURLOut{}, err
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, UploadURLOut{}, err
	}
	token, exp, err := s.cfg.Pages.NewUploadLink(ctx, t.ID, t.Key, in.Title)
	if err != nil {
		return nil, UploadURLOut{}, err
	}
	u := s.cfg.BaseURL + "/page-uploads/" + token
	return nil, UploadURLOut{
		UploadURL: u, ExpiresAt: exp.UTC().Format(time.RFC3339),
		How: "curl -F file=@<page.html> " + u,
	}, nil
}
