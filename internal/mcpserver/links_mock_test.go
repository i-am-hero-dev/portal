package mcpserver_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

const meetingLink = "obsidian://open?vault=Notes&file=meetings%2F2026-11-26"

// Links go to the service as they are and come back from the answers; an omitted
// list is left alone, [] clears it, and the service's refusal is said.
func TestMCP_TaskLinks(t *testing.T) {
	r := newRig(t)
	r.noComments()
	jsonObsidian := "vault=Notes\\u0026file=meetings%2F2026-11-26" // Go JSON escapes "&"
	made := r.creates("WORK-2", func(in *task.CreateInput) bool {
		return reflect.DeepEqual(in.Links, []taskmodel.Link{{Kind: "transcript", Title: "Standup", URL: meetingLink, Note: "see 12:40"}})
	})
	made.Links = []taskmodel.Link{{Kind: "transcript", URL: meetingLink}}
	r.has(made)
	set := []taskmodel.Link{{Kind: "pr", Title: "Fix redirect", URL: "https://github.com/acme/app/pull/42"}, {Kind: "transcript", URL: meetingLink}}
	sends := func(want []taskmodel.Link) func(in *task.UpdateInput) bool {
		return func(in *task.UpdateInput) bool { return in.Links != nil && reflect.DeepEqual(*in.Links, want) }
	}
	r.updates(r.work, sends(set), func() { r.work.Links = set })
	bad := []taskmodel.Link{{URL: "JavaScript:alert(1)"}}
	r.tasks.Service.EXPECT().Update(mock.Anything, r.work.ID.Hex(), mock.MatchedBy(sends(bad))).Return(nil, errx.Validation("url must be https://, http:// or obsidian://")).Once()
	r.updates(r.work, func(in *task.UpdateInput) bool { return in.Links == nil && in.Title != nil }, nil)
	r.updates(r.work, sends([]taskmodel.Link{}), func() { r.work.Links = nil })
	r.serve()
	update := func(more map[string]any) map[string]any {
		more["task_key"] = "WORK-1"
		return more
	}

	text := r.must("create_task", map[string]any{"project_key": "WORK", "title": "from a meeting", "links": []map[string]any{{"kind": "transcript", "title": "Standup", "url": meetingLink, "note": "see 12:40"}}})
	assert.Contains(t, text, jsonObsidian)
	r.must("update_task", update(map[string]any{"links": []map[string]any{{"kind": "pr", "title": "Fix redirect", "url": set[0].URL}, {"kind": "transcript", "url": meetingLink}}}))
	text = r.must("get_task", map[string]any{"task_key": "WORK-1"})
	assert.Contains(t, text, "https://github.com/acme/app/pull/42")
	assert.Contains(t, text, jsonObsidian)
	assert.Contains(t, r.refused("update_task", update(map[string]any{"links": []map[string]any{{"url": "JavaScript:alert(1)"}}})), "https://")
	assert.Contains(t, r.must("update_task", update(map[string]any{"title": "renamed"})), "pull/42", "omitted links stay")
	assert.NotContains(t, r.must("update_task", update(map[string]any{"links": []map[string]any{}})), "pull/42", "[] clears")
}

// The source comes back with its offset as hh:mm:ss; a bad offset or date is
// refused before anything is asked of the service; clear_source is passed on.
func TestMCP_TaskSource(t *testing.T) {
	r := newRig(t)
	r.noComments()
	sent := func(in *taskmodel.Source) bool {
		return in != nil && in.Kind == "meeting" && in.Offset == 4395 && in.At != nil && in.Quote == "we must order the seeds in March"
	}
	made := r.creates("WORK-2", func(in *task.CreateInput) bool { return sent(in.Source) })
	at := timeAt("2026-11-26T00:00:00Z")
	made.Source = &taskmodel.Source{Kind: "meeting", Title: "Garden club call", At: &at, Offset: 4395, Quote: "we must order the seeds in March", URL: meetingLink}
	r.has(made)
	r.updates(r.work, func(in *task.UpdateInput) bool { return sent(in.Source) }, func() { r.work.Source = made.Source })
	r.tasks.Service.EXPECT().Update(mock.Anything, r.work.ID.Hex(), mock.MatchedBy(func(in *task.UpdateInput) bool {
		return in.Source != nil && in.Source.Title == "x"
	})).Return(nil, errx.Validation("url must be https://, http:// or obsidian://")).Once()
	r.updates(r.work, func(in *task.UpdateInput) bool { return in.Source == nil && !in.ClearSource }, nil)
	r.updates(r.work, func(in *task.UpdateInput) bool { return in.ClearSource }, func() { r.work.Source = nil })
	r.serve()
	src := map[string]any{"kind": "meeting", "title": "Garden club call", "at": "2026-11-26", "offset": "1h13m15s", "quote": "we must order the seeds in March", "url": meetingLink}
	update := func(more map[string]any) map[string]any {
		more["task_key"] = "WORK-1"
		return more
	}

	text := r.must("create_task", map[string]any{"project_key": "WORK", "title": "from a meeting", "source": src})
	assert.Contains(t, text, `"offset":"01:13:15"`)
	assert.Contains(t, text, "order the seeds in March")
	assert.NotContains(t, r.must("get_task", map[string]any{"task_key": "WORK-1"}), `"source"`, "a task without a source has none")
	r.must("update_task", update(map[string]any{"source": src}))
	text = r.must("get_task", map[string]any{"task_key": "WORK-1"})
	assert.Contains(t, text, `"at":"2026-11-26"`)
	assert.Contains(t, text, `"title":"Garden club call"`)
	r.refused("update_task", update(map[string]any{"source": map[string]any{"title": "x", "url": "javascript:alert(1)"}}))
	for _, bad := range []map[string]any{{"title": "x", "offset": "soon"}, {"title": "x", "at": "yesterday"}} {
		r.refused("update_task", update(map[string]any{"source": bad}))
	}
	assert.Contains(t, r.must("update_task", update(map[string]any{"title": "renamed"})), "Garden club call", "omitted source stays")
	assert.NotContains(t, r.must("update_task", update(map[string]any{"clear_source": true})), "Garden club call")
}

// list_tasks_by_link looks up the normalised link and shows what the service,
// which reads inside the caller's areas, returns.
func TestMCP_ListTasksByLink(t *testing.T) {
	r := newRig(t)
	links := taskmocks.NewLinkQueries(t)
	r.cfg.LinkQueries = links
	second := r.newTask("WORK-2", "second")
	links.EXPECT().ListByLink(mock.Anything, taskmodel.LinkKey(meetingLink)).Return(tasksOf(r.work, second), nil).Once()
	links.EXPECT().ListByLink(mock.Anything, taskmodel.LinkKey("https://example.com/nobody")).RunAndReturn(func(context.Context, string) ([]*taskmodel.Task, error) {
		return nil, nil
	}).Once()
	r.serve()

	text := r.must("list_tasks_by_link", map[string]any{"url": meetingLink + "#12:40"})
	assert.Contains(t, text, "WORK-1")
	assert.Contains(t, text, "second")
	r.refused("list_tasks_by_link", map[string]any{"url": "javascript:alert(1)"})
	assert.NotContains(t, r.must("list_tasks_by_link", map[string]any{"url": "https://example.com/nobody"}), "WORK-")
}
