package mcpserver_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/mcpserver"
	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/page"
	"iamhero.dev/pkg/areascope"
)

// pageTools wires the page store: task pages on pages.example, public ones on
// share.example.
func (r *rig) pageTools() *mcpmocks.Pages {
	pages := mcpmocks.NewPages(r.t)
	r.cfg.Pages, r.cfg.PagesBaseURL, r.cfg.PublicPagesBaseURL = pages, "https://pages.example", "https://share.example"
	return pages
}

// pageOf is a page of a task, or a public one without a task.
func pageOf(taskID bson.ObjectID, title string) *page.Page {
	p := &page.Page{ID: bson.NewObjectID(), TaskID: taskID, Title: title, Slug: "slug-" + title, Size: 8, Version: 1}
	if taskID.IsZero() {
		p.Kind = page.KindPublic
	}
	return p
}

func limitedToWork(ctx context.Context) context.Context {
	return areascope.With(ctx, &areascope.Scope{Areas: []string{"Work"}})
}

// A task page is removed through its own task only: neither a page of another
// task nor a public one is touched that way.
func TestDeletePage_TaskPage(t *testing.T) {
	r := newRig(t)
	other := r.newTask("WORK-2", "other")
	r.has(other)
	pages := r.pageTools()
	stale, public := pageOf(r.work.ID, "stale"), pageOf(bson.NilObjectID, "pub")
	for _, p := range []*page.Page{stale, public} {
		pages.EXPECT().Get(mock.Anything, p.ID.Hex()).Return(p, nil)
	}
	pages.EXPECT().Delete(mock.Anything, stale.ID.Hex()).Return(stale, nil).Once()
	r.serve()
	del := func(key string, p *page.Page) map[string]any {
		return map[string]any{"task_key": key, "page_id": p.ID.Hex()}
	}

	assert.Contains(t, r.refused("delete_page", del("WORK-2", stale)), "page not found on this task")
	assert.Contains(t, r.refused("delete_page", del("WORK-1", public)), "page not found on this task")
	assert.Contains(t, r.must("delete_page", del("WORK-1", stale)), `"kind":"task"`)
}

// A public page goes only with confirm:true and never for a token limited to
// areas; a task page is not reachable without its task.
func TestDeletePage_PublicNeedsConfirm(t *testing.T) {
	r := newRig(t)
	pages := r.pageTools()
	public, onTask := pageOf(bson.NilObjectID, "pub"), pageOf(r.work.ID, "tp")
	pages.EXPECT().GetPublic(mock.Anything, public.ID.Hex()).Return(public, nil).Twice()
	pages.EXPECT().GetPublic(mock.Anything, onTask.ID.Hex()).Return(nil, page.ErrNotFound).Once()
	r.serve()
	args := map[string]any{"page_id": public.ID.Hex()}

	assert.Contains(t, r.refused("delete_page", args), "needs confirm:true")
	args["confirm"] = true
	r.as = limitedToWork
	assert.Contains(t, r.refused("delete_page", args), "limited to areas")
	r.as = nil
	assert.Contains(t, r.refused("delete_page", map[string]any{"page_id": onTask.ID.Hex(), "confirm": true}), "public page not found")

	pages.EXPECT().Delete(mock.Anything, public.ID.Hex()).Return(public, nil).Once()
	assert.Contains(t, r.must("delete_page", args), `"kind":"public"`)
}

// The public pages are listed with their id, title, size and address on the
// public pages site, and not at all to a token limited to areas.
func TestListPublicPages(t *testing.T) {
	r := newRig(t)
	pages := r.pageTools()
	one, two := pageOf(bson.NilObjectID, "one"), pageOf(bson.NilObjectID, "two")
	pages.EXPECT().ListPublic(mock.Anything).Return([]*page.Page{one, two}, nil).Once()
	r.serve()

	var out mcpserver.ListPublicPagesOut
	require.NoError(t, json.Unmarshal([]byte(r.must("list_public_pages", map[string]any{})), &out))
	require.Len(t, out.Pages, 2)
	assert.Equal(t, page.MaxPublic, out.Limit)
	got := out.Pages[0]
	assert.Equal(t, []any{one.ID.Hex(), "one", "https://share.example/p/slug-one", 8, 1}, []any{got.PageID, got.Title, got.URL, got.Size, got.Version})

	r.as = limitedToWork
	assert.Contains(t, r.refused("list_public_pages", map[string]any{}), "limited to areas")
}

// get_task reads the linked tasks, the pages and their answer counts once each,
// however many dependencies and pages there are.
func TestGetTask_FixedCommandsForLinksAndPageCounts(t *testing.T) {
	for _, n := range []int{1, 5} {
		t.Run(map[int]string{1: "one", 5: "five"}[n], func(t *testing.T) {
			readsLinkedOnce(t, n)
		})
	}
}
