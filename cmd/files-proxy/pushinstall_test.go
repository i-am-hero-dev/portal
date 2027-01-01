package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPushPlist_ArgumentsAreEscapedAndKeptInOrder(t *testing.T) {
	p := pushPlist("/usr/local/bin/files-proxy", []string{"--dir", "/Users/a&b/My <Docs>", "--include", "notes"}, "/tmp/push.log")
	assert.Contains(t, p, "<string>/usr/local/bin/files-proxy</string><string>push</string><string>run</string><string>--dir</string><string>/Users/a&amp;b/My &lt;Docs&gt;</string><string>--include</string><string>notes</string>")
	assert.Contains(t, p, "<key>KeepAlive</key><true/>")
	assert.NotContains(t, p, "ihp_", "no token in the plist")
}

func TestCheckRunArgs(t *testing.T) {
	require.NoError(t, checkRunArgs([]string{"--dir", "/d", "--include", "a", "--include", "b", "--exclude", "*.tmp"}))
	require.Error(t, checkRunArgs([]string{"--dir", "/d"}), "nothing is mirrored without --include")
	require.Error(t, checkRunArgs([]string{"--include", "a"}))
}
