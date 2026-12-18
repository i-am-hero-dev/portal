package runnercli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

// The loop takes no run while free memory is under the limit, and says why.
func TestLoop_FullWhenMemoryIsLow(t *testing.T) {
	l := newLoop(t, &scriptHub{folders: map[string]bool{}})
	mem := 5.0
	l.Doctor.FreeMemGB = func() (float64, error) { return mem, nil }
	require.Equal(t, "5 GB of memory free, a run needs 12 GB", l.full())

	l.Cfg.MinFreeMemGB = 4
	require.Empty(t, l.full(), "a lower limit from the config lets the run in")

	l.Cfg.MinFreeMemGB = 0
	mem = 20
	require.Empty(t, l.full())
}

func TestLinuxFreeMemGB_ReadsMemAvailable(t *testing.T) {
	p := filepath.Join(t.TempDir(), "meminfo")
	require.NoError(t, os.WriteFile(p, []byte("MemTotal:       32768000 kB\nMemFree:  100 kB\nMemAvailable:   8388608 kB\n"), 0o600))
	got, err := linuxFreeMemGB(p)
	require.NoError(t, err)
	require.InDelta(t, 8.0, got, 0.001)

	require.NoError(t, os.WriteFile(p, []byte("MemTotal: 1 kB\n"), 0o600))
	_, err = linuxFreeMemGB(p)
	require.Error(t, err)
}

func TestDarwinFreeMemGB_Real(t *testing.T) {
	if _, err := os.Stat("/usr/sbin/sysctl"); err != nil {
		t.Skip("no sysctl")
	}
	got, err := freeMemGB()
	require.NoError(t, err)
	require.Positive(t, got)
}

func TestDoctor_MemoryLine(t *testing.T) {
	cfg := &Config{DataDir: t.TempDir(), MaxRuns: 1, MinFreeGB: 1}
	d := fakeDoctor(100, nil)
	d.FreeMemGB = func() (float64, error) { return 3, nil }
	c := d.memory(cfg)
	require.Equal(t, model.CheckWarn, c.Level)
	require.Equal(t, "3 GB of memory free, a run needs 12 GB", c.Detail)
	require.False(t, Failed([]model.Check{c}), "low memory waits, it does not fail the doctor")
}

func TestSameReason_IgnoresNumbers(t *testing.T) {
	require.Equal(t, sameReason("9 GB of memory free, a run needs 12 GB"), sameReason("11 GB of memory free, a run needs 12 GB"))
	require.NotEqual(t, sameReason("1 of 2 runs going"), sameReason("9 GB of memory free, a run needs 12 GB"))
}

func TestLoop_FullRoundsMemoryDown(t *testing.T) {
	l := newLoop(t, &scriptHub{folders: map[string]bool{}})
	l.Doctor.FreeMemGB = func() (float64, error) { return 11.7, nil }
	require.Equal(t, "11 GB of memory free, a run needs 12 GB", l.full())
}
