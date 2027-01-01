package main

import (
	"testing"

	"github.com/i-am-hero-dev/agents/providers/claude/runner"
	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/assistant/protocol"
)

func TestSetupTurn_NoFilesIsMCPOnly(t *testing.T) {
	st := setupTurn(&protocol.RunRequest{Model: "m"}, "/tmp/turn-1")
	e := runner.New(st.opts...).Effective(runner.Input{PermissionMode: st.mode, ExtraArgs: st.extra})
	assert.Equal(t, []string{"iamhero"}, e.Lockdown, "no built-in tools")
	assert.Equal(t, []string{"--setting-sources", ""}, e.ExtraArgs)
	assert.Empty(t, st.mode)
}

func TestSetupTurn_FilesAllowReadOnlyInAttachments(t *testing.T) {
	st := setupTurn(&protocol.RunRequest{Files: []protocol.File{{Name: "a.png"}}}, "/tmp/turn-1")
	e := runner.New(st.opts...).Effective(runner.Input{PermissionMode: st.mode, ExtraArgs: st.extra})
	assert.False(t, e.SkipPerms, "permissions must be enforced so the Read rule holds")
	assert.Equal(t, "default", e.PermissionMode)
	assert.Equal(t, []string{"mcp__iamhero__*", "Read(//tmp/turn-1/attachments/**)"}, e.AllowedTools)
	assert.Equal(t, []string{"--tools", "Read", "--strict-mcp-config", "--setting-sources", ""}, e.ExtraArgs)
	assert.Empty(t, e.Lockdown)
}
