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

func TestValidateAndDetect_ByHost(t *testing.T) {
	tests := []struct {
		url  string
		want SourceType
		key  string
	}{
		// The name of a known system elsewhere in the address of another site.
		{"https://evil.example/github.com/acme/app/pull/1", SourceOther, ""},
		{"https://evil.example/github.com/acme/app/issues/1", SourceOther, ""},
		{"https://evil.example/?u=https://github.com/acme/app/pull/1", SourceOther, ""},
		{"https://evil.example/#github.com/acme/app/pull/1", SourceOther, ""},
		{"https://github.com@evil.example/acme/app/pull/1", SourceOther, ""},
		{"https://github.com.evil.example/acme/app/pull/1", SourceOther, ""},
		{"https://notgithub.com/acme/app/pull/1", SourceOther, ""},
		{"https://evil.example/x.atlassian.net/browse/DEMO-1", SourceOther, ""},
		{"https://acme.atlassian.net.evil.example/browse/DEMO-1", SourceOther, ""},
		{"https://evil.example/jira.acme.example/browse/DEMO-1", SourceOther, ""},
		{"https://evil.example/acme.slack.com/archives/C1", SourceOther, ""},
		{"https://notslack.com/archives/C1", SourceOther, ""},
		// The systems themselves, also in the less usual forms.
		{"https://GitHub.com/acme/app/pull/1/files#diff", SourceGitHubIssue, "acme/app#1"},
		{"https://www.github.com/acme/app/issues/2?x=1", SourceGitHubIssue, "acme/app#2"},
		{"https://github.com/acme/app", SourceOther, ""},
		{"https://jira.acme.example:8443/browse/DEMO-2", SourceJira, "DEMO-2"},
		{"https://acme.enterprise.slack.com/archives/C1/p2", SourceSlack, ""},
	}
	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			st, key, err := ValidateAndDetect(tt.url)
			require.NoError(t, err)
			assert.Equal(t, tt.want, st)
			assert.Equal(t, tt.key, key)
		})
	}
}
