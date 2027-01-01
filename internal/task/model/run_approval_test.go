package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRunApproval_Covers(t *testing.T) {
	a := &RunApproval{Template: "jira-sync", Secrets: []string{"JIRA_TOKEN"}, Hosts: []string{"*.atlassian.net"}}
	assert.True(t, a.Covers("jira-sync", []string{"JIRA_TOKEN"}, []string{"*.atlassian.net"}))
	assert.True(t, a.Covers("jira-sync", nil, nil), "asking for less is fine")
	assert.False(t, a.Covers("jira-sync", []string{"JIRA_TOKEN", "SLACK"}, nil), "a new secret needs the owner")
	assert.False(t, a.Covers("jira-sync", nil, []string{"evil.com"}), "a new host needs the owner")
	assert.False(t, a.Covers("other", nil, nil))
	var none *RunApproval
	assert.False(t, none.Covers("jira-sync", nil, nil))
}
