package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGitHubApp_Libraries(t *testing.T) {
	c := GitHubAppConfig{Libraries: "Acme/Lib=acme/private/check.yml"}
	got, err := c.LibraryList()
	require.NoError(t, err)
	assert.Equal(t, []Library{{Repo: "acme/lib", CheckRepo: "acme/private", Workflow: "check.yml"}}, got)
	for _, bad := range []string{"acme/lib", "acme/lib=check.yml", "acme/lib=acme/check.yml", "acme/lib=acme/private/check.sh", "lib=acme/private/check.yml"} {
		c.Libraries = bad
		_, err = c.LibraryList()
		require.Error(t, err, bad)
	}
}

func TestGitHubApp_TestWorkflows(t *testing.T) {
	c := GitHubAppConfig{TagRepos: "acme/app", TestWorkflows: "Acme/App=main-tests.yml, acme/portal=ci.yaml"}
	got, err := c.TestWorkflowOf()
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"acme/app": "main-tests.yml", "acme/portal": "ci.yaml"}, got)
	assert.Equal(t, []string{"acme/app", "acme/portal"}, c.VerdictRepos())
	assert.Empty(t, (&GitHubAppConfig{}).VerdictRepos())

	for _, bad := range []string{"acme/app", "acme=ci.yml", "acme/app=../ci.yml", "acme/app=ci.sh", "acme/app="} {
		c.TestWorkflows = bad
		_, err = c.TestWorkflowOf()
		require.Error(t, err, bad)
	}
}
