package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	tagmocks "iamhero.dev/internal/runner/tags/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// templates are the verify templates that there are.
func templates(t *testing.T, list ...proto.VerifyTemplate) *tagmocks.TemplateLister {
	t.Helper()
	m := tagmocks.NewTemplateLister(t)
	m.EXPECT().List(mock.Anything, mock.Anything).Return(list, nil).Maybe()
	return m
}

// The run carries the template as it is at queue time —
// name, version, level, secrets and hosts — for the lease and the run line.
func TestApplyTemplate(t *testing.T) {
	s := &Runs{templates: templates(t, proto.VerifyTemplate{Name: "jira-sync", Version: 3, Level: proto.LevelProject, Secrets: []string{"JIRA_TOKEN"}, Hosts: []string{"*.atlassian.net"}})}
	task := &taskmodel.Task{Key: "HERO-1",
		Tags:       []taskmodel.TagPair{{Key: "template", Value: "jira-sync"}},
		TagHistory: []taskmodel.TagChange{{Key: "template", Value: "jira-sync", By: "you", At: utc.Now()}}}
	r := &model.Run{}
	require.NoError(t, s.applyTemplate(context.Background(), task, r))
	assert.Equal(t, "jira-sync", r.Template)
	assert.Equal(t, 3, r.TemplateVersion)
	assert.Equal(t, proto.LevelProject, r.TemplateLevel)
	assert.Equal(t, []string{"JIRA_TOKEN"}, r.TemplateSecrets)
	assert.Equal(t, []string{"*.atlassian.net"}, r.TemplateHosts)

	task.Tags[0].Value, task.TagHistory[0].Value = "gone", "gone"
	require.ErrorContains(t, s.applyTemplate(context.Background(), task, &model.Run{}), "no template gone")

	require.NoError(t, s.applyTemplate(context.Background(), &taskmodel.Task{Key: "HERO-2"}, &model.Run{}))
}
