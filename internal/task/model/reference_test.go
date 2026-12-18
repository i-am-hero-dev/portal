package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateAndDetect_EmptyURL(t *testing.T) {
	_, _, err := ValidateAndDetect("")
	require.ErrorIs(t, err, ErrReferenceURLRequired)
}

func TestValidateAndDetect_WhitespaceOnly(t *testing.T) {
	_, _, err := ValidateAndDetect("   ")
	require.ErrorIs(t, err, ErrReferenceURLRequired)
}

func TestValidateAndDetect_HTTPUrl(t *testing.T) {
	_, _, err := ValidateAndDetect("http://github.com/owner/repo/issues/1")
	require.ErrorIs(t, err, ErrReferenceURLInvalid)
}

func TestValidateAndDetect_MalformedURL(t *testing.T) {
	_, _, err := ValidateAndDetect("not-a-url")
	require.ErrorIs(t, err, ErrReferenceURLInvalid)
}

func TestValidateAndDetect_NoHost(t *testing.T) {
	_, _, err := ValidateAndDetect("https://")
	require.ErrorIs(t, err, ErrReferenceURLInvalid)
}

func TestValidateAndDetect_GitHubIssue(t *testing.T) {
	st, key, err := ValidateAndDetect("https://github.com/owner/repo/issues/42")
	require.NoError(t, err)
	assert.Equal(t, SourceGitHubIssue, st)
	assert.Equal(t, "owner/repo#42", key)
}

func TestValidateAndDetect_GitHubPR(t *testing.T) {
	st, key, err := ValidateAndDetect("https://github.com/owner/repo/pull/99")
	require.NoError(t, err)
	assert.Equal(t, SourceGitHubIssue, st)
	assert.Equal(t, "owner/repo#99", key)
}

func TestValidateAndDetect_JiraAtlassian(t *testing.T) {
	st, key, err := ValidateAndDetect("https://myteam.atlassian.net/browse/PROJ-123")
	require.NoError(t, err)
	assert.Equal(t, SourceJira, st)
	assert.Equal(t, "PROJ-123", key)
}

func TestValidateAndDetect_JiraSelfHosted(t *testing.T) {
	st, key, err := ValidateAndDetect("https://jira.example.com/browse/TASK-456")
	require.NoError(t, err)
	assert.Equal(t, SourceJira, st)
	assert.Equal(t, "TASK-456", key)
}

func TestValidateAndDetect_Slack(t *testing.T) {
	st, key, err := ValidateAndDetect("https://myworkspace.slack.com/archives/C12345/p67890")
	require.NoError(t, err)
	assert.Equal(t, SourceSlack, st)
	assert.Equal(t, "", key)
}

func TestValidateAndDetect_GenericURL(t *testing.T) {
	st, key, err := ValidateAndDetect("https://docs.google.com/some-doc")
	require.NoError(t, err)
	assert.Equal(t, SourceOther, st)
	assert.Equal(t, "", key)
}
