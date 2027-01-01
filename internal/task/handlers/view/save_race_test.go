package view_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/handlers/view"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/formbase"
)

// written is one task that an agent writes while the page saves it: before its
// read, or between the read and the write. A save that names what it compared
// with is refused when the task was written since, as the service does it.
type written struct {
	stored       model.Task
	lateAgent    bool // after the handler's read, else before its write
	agentWrote   bool
	agentChanges func(*model.Task)
}

func (w *written) agent() {
	if !w.agentWrote {
		w.agentWrote = true
		w.agentChanges(&w.stored)
		w.stored.Rev++
	}
}

func (w *written) service(t *testing.T) *mocks.Service {
	svc := mocks.NewService(t)
	svc.EXPECT().GetByID(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, string) (*model.Task, error) {
		got := w.stored
		if w.lateAgent {
			w.agent()
		}
		return &got, nil
	}).Maybe() // the title editor saves without a read
	svc.EXPECT().Update(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, _ string, in *task.UpdateInput) (*model.Task, error) {
		w.agent()
		if in.From != nil && in.From.Rev != w.stored.Rev {
			return nil, task.ErrTaskChanged
		}
		for to, v := range map[*string]*string{&w.stored.Title: in.Title, &w.stored.Description: in.Description} {
			if v != nil {
				*to = *v
			}
		}
		w.stored.Rev++
		got := w.stored
		return &got, nil
	}).Maybe()
	return svc
}

// TestSave_AgentWritesBetweenReadAndWrite: a save compares the form with the
// task and then writes. An agent that writes before or after that read keeps its
// text: the other field is saved, the same field is refused.
func TestSave_AgentWritesBetweenReadAndWrite(t *testing.T) {
	edited := func(title, desc string) string {
		return url.Values{
			"title": {title}, formbase.Name("title"): {formbase.Token("The task")},
			"description": {desc}, formbase.Name("description"): {formbase.Token("")},
		}.Encode()
	}
	for name, tc := range map[string]struct {
		route, form string
		code        int
		title       string
	}{
		"form, other field":  {"PUT /tasks/:id", edited("Mine", ""), http.StatusOK, "Mine"},
		"form, same field":   {"PUT /tasks/:id", edited("The task", "mine"), http.StatusConflict, "The task"},
		"description editor": {"PUT /tasks/:id/inline/desc", "original=&description=mine", http.StatusConflict, "The task"},
		"title editor":       {"PUT /tasks/:id/inline/title", "title=Mine", http.StatusOK, "Mine"},
	} {
		for moment, late := range map[string]bool{"after the comparison": true, "before the write": false} {
			t.Run(name+", "+moment, func(t *testing.T) {
				t.Parallel()
				w := &written{stored: model.Task{ID: bson.NewObjectID(), Title: "The task"}, lateAgent: late,
					agentChanges: func(x *model.Task) { x.Description = "from the agent" }}
				app := newApp()
				view.New(w.service(t), nil, zap.NewNop()).RegisterRoutes(app)

				path := fill(map[string]string{":id": w.stored.ID.Hex()}, tc.route)
				code, body := ask(t, app, alice, path, tc.form)
				require.Equal(t, tc.code, code, body)
				require.True(t, w.agentWrote)
				require.Equal(t, []string{tc.title, "from the agent"}, []string{w.stored.Title, w.stored.Description})
			})
		}
	}
}

// An agent adds a link while the panel adds or removes its own: the list is
// made again from the newer task, and the agent's link stays.
func TestLinkPanel_KeepsTheLinkAnAgentAdded(t *testing.T) {
	const agentLink = "https://example.com/agent"
	for name, tc := range map[string]struct {
		route, body string
		want        []string
	}{
		"add":    {"POST /tasks/:id/links", form("url", "https://example.com/second"), []string{linkURL, agentLink, "https://example.com/second"}},
		"remove": {"DELETE /tasks/:id/links/0", form("url", linkURL), []string{agentLink}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			stored := model.Task{ID: bson.NewObjectID(), Links: []model.Link{{URL: linkURL}}}
			svc := mocks.NewService(t)
			svc.EXPECT().GetByID(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, string) (*model.Task, error) {
				got := stored
				return &got, nil
			}).Twice()
			svc.EXPECT().Update(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(context.Context, string, *task.UpdateInput) (*model.Task, error) {
				stored.Links = append(stored.Links, model.Link{URL: agentLink})
				return nil, task.ErrTaskChanged
			}).Once()
			svc.EXPECT().Update(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, _ string, in *task.UpdateInput) (*model.Task, error) {
				stored.Links = *in.Links
				return &stored, nil
			}).Once()
			app := newApp()
			view.NewLinkHandler(svc, zap.NewNop()).RegisterRoutes(app)

			code, body := ask(t, app, alice, fill(map[string]string{":id": stored.ID.Hex()}, tc.route), tc.body)
			require.Equal(t, http.StatusOK, code, body)
			urls := make([]string, 0, len(stored.Links))
			for _, l := range stored.Links {
				urls = append(urls, l.URL)
			}
			require.Equal(t, tc.want, urls)
		})
	}
}
