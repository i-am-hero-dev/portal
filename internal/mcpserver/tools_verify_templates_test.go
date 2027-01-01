package mcpserver_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// Only the owner edits verify templates: a run token (an agent) cannot
// weaken the checks its own work is judged by.
func TestSetVerifyTemplate_OwnerOnlyAndValidated(t *testing.T) {
	var put []string
	store := mocks.NewVerifyTemplateStore(t)
	store.EXPECT().Put(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, _ string, tpl *proto.VerifyTemplate) (int, error) {
		put = append(put, tpl.Name)
		return 2, nil
	}).Once()
	store.EXPECT().List(mock.Anything, mock.Anything).Return(proto.BuiltinVerifyTemplates(), nil).Maybe()
	s := mcpserver.Bare(&mcpserver.Config{VerifyTemplates: store})
	write := &model.Token{Name: "laptop", Scopes: []string{model.ScopeTasksWrite}}
	owner := tokenhandlers.WithToken(context.Background(), write)
	exp := utc.Now().Add(time.Hour)
	run := tokenhandlers.WithToken(context.Background(), &model.Token{RunID: "r1", TaskKey: "HERO-1", ExpiresAt: &exp, Scopes: []string{model.ScopeTasksWrite}})
	good := mcpserver.SetVerifyTemplateIn{Name: "go", Image: "img:2", Commands: []string{"make check"}}

	_, out, err := mcpserver.SetVerifyTemplate(s, owner, nil, good)
	require.NoError(t, err)
	assert.Equal(t, 2, out.Version)

	_, _, err = mcpserver.SetVerifyTemplate(s, run, nil, good)
	assert.Equal(t, 403, errx.HTTPStatus(err))

	for _, bad := range []mcpserver.SetVerifyTemplateIn{
		{Name: "Go!", Image: "i", Commands: []string{"x"}},
		{Name: "go", Commands: []string{"x"}},
		{Name: "go", Image: "i"},
		{Name: "go", Image: "i", Commands: []string{""}},
	} {
		_, _, err = mcpserver.SetVerifyTemplate(s, owner, nil, bad)
		assert.Equal(t, 422, errx.HTTPStatus(err), "%+v", bad)
	}
	assert.Equal(t, []string{"go"}, put)
}

func TestValidAgentAccess(t *testing.T) {
	require.NoError(t, mcpserver.ValidAgentAccess([]string{"JIRA_TOKEN"}, []string{"*.atlassian.net", "api.example.com:443"}))
	for _, bad := range [][2][]string{
		{{"jira_token"}, nil},
		{nil, {"*"}},
		{nil, {"https://x.com"}},
		{nil, {"x.com/path"}},
		{nil, {"localhost"}},
	} {
		assert.Error(t, mcpserver.ValidAgentAccess(bad[0], bad[1]), "%v", bad)
	}
	in := mcpserver.SetVerifyTemplateIn{Name: "jira-sync", Image: "i", Secrets: []string{"JIRA_TOKEN"}}
	require.NoError(t, mcpserver.ValidTemplate(&in), "a work template may check nothing")
}
