package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/project"
	projectmodel "iamhero.dev/internal/project/model"
	taskmocks "iamhero.dev/internal/task/mocks"
	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/errx"
)

// What the services hide from a token limited to areas, no tool reaches another
// way: each refuses on the failed lookup and asks for nothing else.
func TestMCP_HiddenTaskIsReachedByNoTool(t *testing.T) {
	r := newRig(t)
	r.hasNot("DEMO-1")
	r.cfg.LinkEditor, r.cfg.ReviewLog, r.cfg.Merger = taskmocks.NewLinkEditor(t), taskmocks.NewReviewLog(t), mcpmocks.NewMerger(t)
	r.serve()

	text := r.must("list_projects", map[string]any{})
	assert.Contains(t, text, "WORK")
	assert.NotContains(t, text, "DEMO")

	hidden := map[string]any{"task_key": "DEMO-1"}
	with := func(k string, v any) map[string]any { return map[string]any{"task_key": "DEMO-1", k: v} }
	for tool, args := range map[string]map[string]any{
		"get_task":       hidden,
		"review_history": hidden,
		"claim_task":     hidden,
		"release_task":   hidden,
		"list_verdicts":  {"project_key": "DEMO"},
		"update_task":    with("title", "hijacked"),
		"comment_task":   with("body", "hi"),
		"set_tag":        with("key", "x"),
		"remove_tag":     with("key", "x"),
		"add_link":       with("url", "https://example.com/x"),
		"remove_link":    with("url", "https://example.com/x"),
		"merge_tasks":    {"target_key": "WORK-1", "source_keys": []string{"DEMO-1"}},
		"create_task":    {"project_key": "DEMO", "title": "sneaky"},
	} {
		assert.Contains(t, r.refused(tool, args), "not found", tool)
	}
	assert.Contains(t, r.refused("update_task", map[string]any{"task_key": "WORK-1", "depends_on": []string{"DEMO-1"}}), "not found")
}

// The inbox refusal of a limited token is said, adding to the inbox works, and
// the area of a project is the service's to decide: the tools pass it on and
// answer the stored spelling.
func TestMCP_InboxAndProjectAreasFollowTheServices(t *testing.T) {
	r := newRig(t)
	inbox := mcpmocks.NewInbox(t)
	r.cfg.Inbox = inbox
	inbox.EXPECT().List(mock.Anything).Return(nil, errx.Forbidden("the inbox is not available to a token limited to areas")).Once()
	inbox.EXPECT().Capture(mock.Anything, "from work", thoughtmodel.SourceMCP).Return(&thoughtmodel.Thought{Content: "from work"}, nil).Once()

	outside := errx.Forbidden("outside the areas of this token")
	made := &projectmodel.Project{Key: "NEW", Name: "New work thing", Area: "Work"}
	create := func(area string) any {
		return mock.MatchedBy(func(in *project.CreateInput) bool { return in.Area == area })
	}
	r.projects.EXPECT().Create(mock.Anything, create("")).Return(made, nil).Once()
	r.projects.EXPECT().Create(mock.Anything, create("work")).Return(made, nil).Once()
	r.projects.EXPECT().Create(mock.Anything, create("Home")).Return(nil, outside).Once()
	update := func(area string) any {
		return mock.MatchedBy(func(in *project.UpdateInput) bool { return in.Area != nil && *in.Area == area })
	}
	r.projects.EXPECT().Update(mock.Anything, r.project.ID.Hex(), update("WORK")).Return(r.project, nil).Once()
	r.projects.EXPECT().Update(mock.Anything, r.project.ID.Hex(), update("Home")).Return(nil, outside).Once()
	r.serve()

	assert.Contains(t, r.refused("list_inbox", map[string]any{}), "limited to areas")
	r.must("add_to_inbox", map[string]any{"content": "from work"})
	assert.Contains(t, r.must("create_project", map[string]any{"name": "New work thing"}), `"area":"Work"`)
	assert.Contains(t, r.must("create_project", map[string]any{"name": "Lower case", "area": "work"}), `"area":"Work"`)
	assert.Contains(t, r.must("update_project", map[string]any{"project_key": "WORK", "area": "WORK"}), `"area":"Work"`)
	assert.Contains(t, r.refused("create_project", map[string]any{"name": "Elsewhere", "area": "Home"}), "outside the areas")
	assert.Contains(t, r.refused("update_project", map[string]any{"project_key": "WORK", "area": "Home"}), "outside the areas")
}
