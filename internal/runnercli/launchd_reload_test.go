package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// An agent installed as a background job is the same definition otherwise:
// install only asks it to restart, and the new binary reloads it before it
// takes work.
func TestPlist_IsAStandardJob(t *testing.T) {
	want := Plist("/u/bin/iamhero", "/usr/bin")
	assert.Contains(t, want, standardType)
	installed := strings.Replace(want, standardType, backgroundType, 1)
	assert.NotEqual(t, want, installed)
	assert.True(t, sameDefinition(withStandardType(installed), want, oldPlistArgs, newPlistArgs))
	old := strings.Replace(installed, newPlistArgs, oldPlistArgs, 1)
	assert.True(t, sameDefinition(withStandardType(old), want, oldPlistArgs, newPlistArgs))
}

// A serve somebody started by hand never touches the installed agent.
func TestLeaveBackground_OnlyTheAgentItself(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XPC_SERVICE_NAME", "0")
	p, err := PlistPath()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
	require.NoError(t, os.WriteFile(p, []byte(backgroundType), 0o600))
	start := time.Now()
	LeaveBackground(context.Background(), zap.NewNop())
	assert.Less(t, time.Since(start), reloadWait/2)
	have, err := os.ReadFile(p)
	require.NoError(t, err)
	assert.Equal(t, backgroundType, string(have))
}

// A job that starts after serve went on would cut off the run serve took.
func TestReloadAgent_TooLateDoesNothing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p, err := PlistPath()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
	require.NoError(t, os.WriteFile(p, []byte(backgroundType), 0o600))
	require.ErrorContains(t, reloadInTime(strconv.FormatInt(time.Now().Add(-time.Second).Unix(), 10)), "too late")
	have, err := os.ReadFile(p)
	require.NoError(t, err)
	assert.Equal(t, backgroundType, string(have))
}

// The real launchd: a loaded background job is replaced by a standard one.
func TestReloadAgent_RealLaunchd(t *testing.T) {
	if keeperManager() != "launchd" || launchctl("print", launchDomain()) != nil {
		t.Skip("needs the launchd of a logged-in user")
	}
	label := "dev.iamhero.test-reload-" + strconv.Itoa(os.Getpid())
	dir, err := os.MkdirTemp("/tmp", "ihr-") // launchd trusts no file on an external volume
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = launchctl("bootout", launchDomain()+"/"+label)
		_ = os.RemoveAll(dir)
	})
	p := filepath.Join(dir, "agent.plist")
	job := `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>Label</key><string>` + label +
		`</string><key>ProgramArguments</key><array><string>/bin/sleep</string><string>300</string></array>` + backgroundType + `</dict></plist>`
	require.NoError(t, os.WriteFile(p, []byte(job), 0o600))
	require.NoError(t, launchctl("bootstrap", launchDomain(), p))
	spawnType := func() string {
		out, err := execOutput(context.Background(), "/bin/launchctl", "print", launchDomain()+"/"+label)
		require.NoError(t, err)
		_, rest, _ := strings.Cut(out, "spawn type = ")
		line, _, _ := strings.Cut(rest, "\n")
		return line
	}
	before := spawnType()
	require.NoError(t, loadAsStandard(p, label, time.Millisecond))
	assert.Contains(t, before, "background")
	assert.NotContains(t, spawnType(), "background")
}
