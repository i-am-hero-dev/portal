package view_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/internal/project/views"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/formbase"
)

// opened is the edit form as the browser holds it for p: every field and its base.
func opened(p *model.Project) url.Values {
	form := url.Values{}
	for _, f := range views.EditFields(p) {
		form.Set(f.Name, strings.ReplaceAll(f.Value, "\n", "\r\n"))
		form.Set(formbase.Name(f.Name), formbase.Token(f.Value))
	}
	return form
}

// save sends the form for a project that is now as given and returns the status,
// where the page goes next and what was written.
func save(t *testing.T, now *model.Project, form url.Values) (status int, next string, wrote *project.UpdateInput) {
	t.Helper()
	app := newTestApp(&mockProjectService{
		getByIDFn: func(context.Context, string) (*model.Project, error) { return now, nil },
		updateFn: func(_ context.Context, _ string, in *project.UpdateInput) (*model.Project, error) {
			wrote = in
			return now, nil
		},
	})
	req := httptest.NewRequest(http.MethodPut, "/projects/"+now.ID.Hex(), strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return resp.StatusCode, resp.Header.Get("HX-Redirect"), wrote
}

func TestUpdate_WritesOnlyWhatTheOwnerChanged(t *testing.T) {
	p := &model.Project{ID: bson.NewObjectID(), Name: "Portal", Description: "one\ntwo", Overview: "old state", Area: "Work"}
	form := opened(p)
	form.Set("area", "Home")
	// An agent wrote the overview while the form was open.
	p.Overview = "new state"

	status, _, wrote := save(t, p, form)

	require.Equal(t, http.StatusOK, status)
	home := "Home"
	require.Equal(t, &project.UpdateInput{Area: &home, From: p}, wrote, "the write is bound to the project that was compared")
}

func TestUpdate_RefusesAFieldThatBothChanged(t *testing.T) {
	p := &model.Project{ID: bson.NewObjectID(), Name: "Portal", Overview: "old state"}
	form := opened(p)
	form.Set("overview", "my state")
	p.Overview = "new state"

	status, _, wrote := save(t, p, form)

	require.Equal(t, http.StatusConflict, status)
	require.Nil(t, wrote)
}

func TestUpdate_NothingChangedWritesNothing(t *testing.T) {
	p := &model.Project{ID: bson.NewObjectID(), Name: "Portal", Description: "one\n\ntwo\n"}

	status, next, wrote := save(t, p, opened(p))

	require.Equal(t, http.StatusOK, status)
	require.Equal(t, "/projects/"+p.ID.Hex(), next)
	require.Nil(t, wrote)
}

func TestUpdate_ClearsAField(t *testing.T) {
	p := &model.Project{ID: bson.NewObjectID(), Name: "Portal", Overview: "old state"}
	form := opened(p)
	form.Set("overview", "")

	_, _, wrote := save(t, p, form)

	empty := ""
	require.Equal(t, &project.UpdateInput{Overview: &empty, From: p}, wrote)
}
