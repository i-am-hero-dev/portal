package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/runnercli"
)

// The usage text tells an owner how to keep a machine off self-update.
func TestUsage_MentionsNoUpdate(t *testing.T) {
	assert.Contains(t, usageText(), `"noUpdate": true`)
}

// Every command of the table has its line in the usage: the help is
// generated from the same list the dispatcher reads.
func TestUsage_ListsEveryCommand(t *testing.T) {
	u := usageText()
	for _, c := range commandList() {
		assert.Contains(t, u, "iamhero "+c.name, c.name)
	}
}

// The new short form and the old `runner` form run the same command.
func TestRun_ShortAndRunnerFormsAgree(t *testing.T) {
	for _, args := range [][]string{{"version"}, {"runner", "version"}} {
		var out bytes.Buffer
		assert.Equal(t, 0, run(context.Background(), args, &out), args)
		assert.Equal(t, runnerVersion()+"\n", out.String(), args)
	}
}

// No command, an unknown one, or a wrong argument count is a usage error.
func TestRun_UsageErrors(t *testing.T) {
	for _, args := range [][]string{nil, {"runner"}, {"nope"}, {"version", "x"}, {"rm"}, {"rm", "a", "--force"}, {"setup", "other"}} {
		assert.Equal(t, 2, run(context.Background(), args, &bytes.Buffer{}), strings.Join(args, " "))
	}
}

// launchd and systemd start the new form.
func TestInstall_UnitsRunServe(t *testing.T) {
	plist := runnercli.Plist("/u/bin/iamhero", "/usr/bin")
	assert.Contains(t, plist, "<string>/u/bin/iamhero</string><string>serve</string>")
	assert.NotContains(t, plist, "<string>runner</string>")
}
