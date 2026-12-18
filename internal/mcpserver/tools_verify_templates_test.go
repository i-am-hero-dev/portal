package mcpserver

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

type memTemplates struct{ put []string }

func (m *memTemplates) List(context.Context, string) ([]proto.VerifyTemplate, error) {
	return proto.BuiltinVerifyTemplates(), nil
}

func (m *memTemplates) Put(_ context.Context, _ string, t *proto.VerifyTemplate) (int, error) {
	m.put = append(m.put, t.Name)
	return 2, nil
}

func (m *memTemplates) Delete(context.Context, string, string) error { return nil }

// Only the owner edits verify templates: a run token (an agent) cannot
// weaken the checks its own work is judged by.
func TestSetVerifyTemplate_OwnerOnlyAndValidated(t *testing.T) {
	store := &memTemplates{}
	s := &Server{cfg: Config{VerifyTemplates: store}}
	write := &model.Token{Name: "laptop", Scopes: []string{model.ScopeTasksWrite}}
	owner := tokenhandlers.WithToken(context.Background(), write)
	exp := utc.Now().Add(time.Hour)
	run := tokenhandlers.WithToken(context.Background(), &model.Token{RunID: "r1", TaskKey: "HERO-1", ExpiresAt: &exp, Scopes: []string{model.ScopeTasksWrite}})
	good := SetVerifyTemplateIn{Name: "go", Image: "img:2", Commands: []string{"make check"}}

	_, out, err := s.setVerifyTemplate(owner, nil, good)
	require.NoError(t, err)
	assert.Equal(t, 2, out.Version)

	_, _, err = s.setVerifyTemplate(run, nil, good)
	assert.Equal(t, 403, errx.HTTPStatus(err))

	for _, bad := range []SetVerifyTemplateIn{
		{Name: "Go!", Image: "i", Commands: []string{"x"}},
		{Name: "go", Commands: []string{"x"}},
		{Name: "go", Image: "i"},
		{Name: "go", Image: "i", Commands: []string{""}},
	} {
		_, _, err = s.setVerifyTemplate(owner, nil, bad)
		assert.Equal(t, 422, errx.HTTPStatus(err), "%+v", bad)
	}
	assert.Equal(t, []string{"go"}, store.put)
}

func TestValidAgentAccess(t *testing.T) {
	require.NoError(t, validAgentAccess([]string{"JIRA_TOKEN"}, []string{"*.atlassian.net", "api.example.com:443"}))
	for _, bad := range [][2][]string{
		{{"jira_token"}, nil},
		{nil, {"*"}},
		{nil, {"https://x.com"}},
		{nil, {"x.com/path"}},
		{nil, {"localhost"}},
	} {
		assert.Error(t, validAgentAccess(bad[0], bad[1]), "%v", bad)
	}
	in := SetVerifyTemplateIn{Name: "jira-sync", Image: "i", Secrets: []string{"JIRA_TOKEN"}}
	require.NoError(t, validTemplate(&in), "a work template may check nothing")
}
