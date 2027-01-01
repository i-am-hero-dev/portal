package runnercli

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// macOS itself says which kinds of sleep are held off, and for whom.
func TestStayAwake(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("only a Mac runner holds off sleep")
	}
	held := func(flags string) string {
		// #nosec G204 -- fixed binary, the argument is our own pid.
		pids, err := exec.CommandContext(t.Context(), "/usr/bin/pgrep", "-f", fmt.Sprintf("caffeinate %s -w %d$", flags, os.Getpid())).Output()
		if err != nil {
			return "" // no such process
		}
		all, err := exec.CommandContext(t.Context(), "/usr/bin/pmset", "-g", "assertions").Output()
		require.NoError(t, err)
		var mine []string
		for line := range strings.Lines(string(all)) {
			if strings.Contains(line, "pid "+strings.TrimSpace(string(pids))+"(") {
				mine = append(mine, line)
			}
		}
		return strings.Join(mine, "")
	}
	release := stayAwake(zap.NewNop())
	require.Eventually(t, func() bool {
		s := held("-i -s")
		return strings.Contains(s, " PreventUserIdleSystemSleep ") && strings.Contains(s, " PreventSystemSleep ")
	}, 10*time.Second, 50*time.Millisecond)
	release()
	require.Empty(t, held("-i -s"))

	// All the time, when the config says so. On mains power -s holds off every sleep.
	hold := func(cfg *Config) func() {
		return newAlwaysAwake(cfg, func() (*Config, error) { return cfg, nil }).hold(t.Context(), zap.NewNop())
	}
	hold(&Config{})()
	require.Empty(t, held("-s"))
	release = hold(&Config{StayAwake: true})
	require.Eventually(t, func() bool { return strings.Contains(held("-s"), " PreventSystemSleep ") }, 10*time.Second, 50*time.Millisecond)
	release()
	require.Empty(t, held("-s"))
}
