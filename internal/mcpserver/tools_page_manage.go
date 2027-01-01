package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/page"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
)

// Managing published pages from an agent: removing a stale page and finding
// the public pages already published. Without these an agent that fixed a
// page left the old one behind, and could not see its public pages at all,
// so it published duplicates the owner had to clean up by hand.

// DeletePageIn is the delete_page input.
type DeletePageIn struct {
	PageID  string `json:"page_id" jsonschema:"page_id from get_task pages, list_public_pages or the upload answer"`
	TaskKey string `json:"task_key,omitempty" jsonschema:"the task the page is on; leave it out for a public page"`
	Confirm bool   `json:"confirm,omitempty" jsonschema:"must be true to remove a public page: its address may already be shared"`
}

// DeletePageOut is the delete_page answer.
type DeletePageOut struct {
	PageID string `json:"page_id"`
	Title  string `json:"title"`
	Kind   string `json:"kind" jsonschema:"task or public"`
	Note   string `json:"note"`
}

// PublicPageView is one row of list_public_pages.
type PublicPageView struct {
	PageID    string `json:"page_id"`
	Title     string `json:"title"`
	URL       string `json:"url" jsonschema:"the address anyone with it can open"`
	Size      int    `json:"size" jsonschema:"bytes"`
	Version   int    `json:"version" jsonschema:"1, plus one per replace"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at,omitempty" jsonschema:"when the content was last replaced; absent if never"`
}

// ListPublicPagesOut is the list_public_pages answer.
type ListPublicPagesOut struct {
	Pages []PublicPageView `json:"pages"`
	Limit int              `json:"limit" jsonschema:"how many public pages the account may hold"`
}

func (s *Server) registerPageManageTools() {
	if s.cfg.Pages == nil || s.cfg.PagesBaseURL == "" {
		return
	}
	addTool(s.mcp, &mcp.Tool{
		Name: "delete_page",
		Description: "Unpublish a page for good: its address answers \"not found\" at once, its answers are deleted, and it no longer counts toward the limits. There is no undo. " +
			"A page of a task: pass task_key and page_id (from get_task pages). " +
			"A public page: leave task_key out and pass page_id with confirm:true; without confirm the call is refused, because its address may already be shared. " +
			"To fix a page, prefer replacing it (page_id on page_upload_url / public_page_upload_url): the address stays. " +
			"Example: {\"task_key\":\"HERO-12\",\"page_id\":\"6b22…\"} or {\"page_id\":\"6b22…\",\"confirm\":true}.",
	}, s.deletePage)
	addTool(s.mcp, &mcp.Tool{
		Name: "list_public_pages",
		Description: "List the account's public pages, newest first: page_id, title, url, size, version. " +
			"Use it before publishing a public page, to replace one that is already there (public_page_upload_url with its page_id) instead of making a second address. " +
			"Task pages are listed by get_task, not here.",
	}, s.listPublicPages)
}

func (s *Server) deletePage(ctx context.Context, _ *mcp.CallToolRequest, in DeletePageIn) (*mcp.CallToolResult, DeletePageOut, error) {
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, DeletePageOut{}, err
	}
	if in.TaskKey != "" {
		t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
		if err != nil {
			return nil, DeletePageOut{}, err
		}
		p, err := s.cfg.Pages.Get(ctx, in.PageID)
		if err != nil || p.TaskID != t.ID {
			return nil, DeletePageOut{}, errx.NotFound("page not found on this task")
		}
		if _, err := s.cfg.Pages.Delete(ctx, p.ID.Hex()); err != nil {
			return nil, DeletePageOut{}, err
		}
		return nil, DeletePageOut{PageID: p.ID.Hex(), Title: p.Title, Kind: "task", Note: "unpublished: the address no longer opens and its answers are gone"}, nil
	}
	// A public page belongs to the whole account, outside every area.
	if areascope.From(ctx) != nil {
		return nil, DeletePageOut{}, errx.Forbidden("a token limited to areas cannot remove public pages")
	}
	p, err := s.cfg.Pages.GetPublic(ctx, in.PageID)
	if err != nil {
		return nil, DeletePageOut{}, errx.NotFound("public page not found; for a page of a task pass task_key")
	}
	if !in.Confirm {
		return nil, DeletePageOut{}, errx.Validation("removing a public page needs confirm:true: its address may already be shared, and there is no undo")
	}
	if _, err := s.cfg.Pages.Delete(ctx, p.ID.Hex()); err != nil {
		return nil, DeletePageOut{}, err
	}
	return nil, DeletePageOut{PageID: p.ID.Hex(), Title: p.Title, Kind: "public", Note: "unpublished: the address answers not found for everyone"}, nil
}

func (s *Server) listPublicPages(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, ListPublicPagesOut, error) {
	if err := requireScope(ctx, model.ScopeTasksRead); err != nil {
		return nil, ListPublicPagesOut{}, err
	}
	if areascope.From(ctx) != nil {
		return nil, ListPublicPagesOut{}, errx.Forbidden("a token limited to areas cannot see public pages")
	}
	list, err := s.cfg.Pages.ListPublic(ctx)
	if err != nil {
		return nil, ListPublicPagesOut{}, err
	}
	out := ListPublicPagesOut{Pages: make([]PublicPageView, 0, len(list)), Limit: page.MaxPublic}
	for _, p := range list {
		v := PublicPageView{
			PageID: p.ID.Hex(), Title: p.Title, URL: page.PublicURL(s.publicPagesOrigin(), p),
			Size: p.Size, Version: p.Version, CreatedAt: p.CreatedAt.UTC().Format(time.RFC3339),
		}
		if p.UpdatedAt != nil {
			v.UpdatedAt = p.UpdatedAt.UTC().Format(time.RFC3339)
		}
		out.Pages = append(out.Pages, v)
	}
	return nil, out, nil
}

// publicPagesOrigin is where public pages are served: their own site when
// one is set up, else the pages domain (the same rule the upload answer uses).
func (s *Server) publicPagesOrigin() string {
	if s.cfg.PublicPagesBaseURL != "" {
		return s.cfg.PublicPagesBaseURL
	}
	return s.cfg.PagesBaseURL
}
