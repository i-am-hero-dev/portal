package view_test

import (
	"net/http"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
)

const scenario = "Scenario: The page opens\n  When the person opens it\n  Then it shows the list"

// changing has every route of the task page that changes data, with a form
// that works for the owner of the task, and the change it asks for.
var changing = map[string][2]string{
	"POST /tasks":                            {form("projectID", "{project}", "title", "New task"), "Create"},
	"PUT /tasks/:id":                         {form("title", "New title", "description", "New text"), "Update"},
	"DELETE /tasks/:id":                      {"", "Delete"},
	"POST /tasks/:id/subtasks":               {form("title", "New subtask"), "Create"},
	"PUT /tasks/:id/reorder":                 {form("order", "1"), "ReorderSubtask"},
	"PUT /tasks/:id/inline/title":            {form("title", "New title"), "Update"},
	"PUT /tasks/:id/inline/desc":             {form("description", "New text"), "Update"},
	"PUT /tasks/:id/inline/type":             {form("type", model.TypeBug), "Update"},
	"PUT /tasks/:id/inline/priority":         {form("priority", model.PriorityHigh), "Update"},
	"PUT /tasks/:id/inline/status":           {form("status", model.StatusInProgress), "Update"},
	"POST /tasks/:id/close-direct":           {form("why", "Not needed any more"), "Update Comment"},
	"POST /tasks/:id/comments":               {form("body", "Hello"), "Comment"},
	"DELETE /tasks/:id/comments/:commentID":  {"", "DeleteComment"},
	"POST /tasks/:id/sheet/release":          {"", "Release"},
	"POST /tasks/:id/references":             {form("url", "https://github.com/acme/app/issues/8"), "AddReference"},
	"DELETE /tasks/:id/references":           {form("url", refURL), "RemoveReference"},
	"POST /tasks/:id/links":                  {form("url", "https://example.com/second"), "Update"},
	"DELETE /tasks/:id/links/:index":         {form("url", linkURL), "Update"},
	"POST /tasks/:id/links/:index/confirm":   {form("url", linkURL), "ConfirmLink"},
	"POST /tasks/:id/scenarios":              {form("text", scenario), "SetScenarios"},
	"POST /tasks/:id/scenarios/:sid":         {form("text", scenario), "SetScenarios"},
	"DELETE /tasks/:id/scenarios/:sid":       {"", "SetScenarios"},
	"POST /tasks/:id/scenarios/:sid/verdict": {form("revs", "0.2.0", "verdict", model.VerdictRejected, "back", "1", "note", "It does not"), "SetVerdict Comment Update"},
	"POST /tasks/:id/prod-checks":            {"", "RunProdChecks"},
	"POST /tasks/:id/questions/:qid/answer":  {form("answer", "Green"), "AnswerQuestion Comment"},
	"POST /tasks/:id/questions/:qid/again":   {"", "AskAgain"},
	"POST /tasks/:id/source":                 {form("kind", model.SourceKindChat, "title", "A chat"), "Update"},
	"DELETE /tasks/:id/source":               {"", "Update"},
	"POST /tasks/:id/parent":                 {form("parent_id", "{other}"), "SetParent"},
	"PUT /tasks/:id/assignee":                {form("assignee", "carol"), "Update"},
}

func fill(ids map[string]string, s string) string {
	keys := make([]string, 0, len(ids))
	for k := range ids {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(a, b int) bool { return len(keys[a]) > len(keys[b]) })
	for _, k := range keys {
		s = strings.ReplaceAll(s, k, ids[k])
		s = strings.ReplaceAll(s, strings.NewReplacer("{", "%7B", "}", "%7D").Replace(k), ids[k])
	}
	return s
}

// A person who knows the ids of a task in another tenant can change nothing
// through its page: every call is made for the tenant of the request, and the
// first refusal ends it. The same request of the owner makes its change.
func TestChangingRoutes_AnotherTenantIsRefused(t *testing.T) {
	for _, r := range newDesk(t).app.GetRoutes(true) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			continue
		}
		assert.Contains(t, changing, r.Method+" "+r.Path, "a new route that changes data: add it to the list")
	}
	for route, tc := range changing {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			d := newDesk(t)
			method := strings.Fields(route)[0]
			path := fill(d.ids(), route)
			body := fill(d.ids(), tc[0])
			require.True(t, strings.HasPrefix(path, method))

			code, text := ask(t, d.app, bob, path, body)
			assert.Equal(t, http.StatusNotFound, code, text)
			assert.NotContains(t, text, "The task", "the answer shows nothing of the task")
			assert.Len(t, d.asked, 1, "nothing is asked after the refusal: %v", d.asked)
			assert.Empty(t, d.done)

			code, text = ask(t, d.app, alice, path, body)
			require.Less(t, code, 300, "the owner: %s", text)
			assert.Equal(t, strings.Fields(tc[1]), d.done)
		})
	}
}
