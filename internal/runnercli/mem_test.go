package runnercli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/internal/runner/model"
)

// The loop takes no run while free memory is under the limit, and says why.
func TestLoop_FullWhenMemoryIsLow(t *testing.T) {
	l := newLoop(t, (&scriptHub{folders: map[string]bool{}}).mock(t))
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
	if _, err := os.Stat(vmStat); err != nil {
		t.Skip("no vm_stat")
	}
	got, err := freeMemGB()
	require.NoError(t, err)
	require.Positive(t, got)
}

func TestDarwinAvailableGB(t *testing.T) {
	// Taken on a 36 GB Mac with 34 GB in swap (sysctl vm.swapusage; vm_stat
	// itself has only the counters Swapins and Swapouts).
	const busy = `Mach Virtual Memory Statistics: (page size of 16384 bytes)
Pages free:                                   155178.
Pages active:                                 562565.
Pages inactive:                               563844.
Pages speculative:                              1274.
Pages wired down:                             290156.
Pages purgeable:                               10918.
File-backed pages:                            371438.
Anonymous pages:                              756245.
Pages occupied by compressor:                 749631.
Swapins:                                     2320068.
Swapouts:                                    6151695.
`
	got, err := darwinAvailableGB(busy)
	require.NoError(t, err)
	require.InDelta(t, 8.202, got, 0.001, "free + file-backed + purgeable; swap changes nothing")

	// An Intel Mac has 4 KB pages.
	got, err = darwinAvailableGB(strings.Replace(busy, "16384", "4096", 1))
	require.NoError(t, err)
	require.InDelta(t, 2.050, got, 0.001)

	for _, bad := range []string{
		"",
		strings.Replace(busy, "page size of 16384", "page size of many", 1),
		strings.Replace(busy, "Pages free:", "Pages gone:", 1),
		strings.Replace(busy, "File-backed pages:", "Backed pages:", 1),
		strings.Replace(busy, "10918.", "?", 1),
	} {
		_, err := darwinAvailableGB(bad)
		require.Error(t, err, "%q", bad)
	}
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
	l := newLoop(t, (&scriptHub{folders: map[string]bool{}}).mock(t))
	l.Doctor.FreeMemGB = func() (float64, error) { return 11.7, nil }
	require.Equal(t, "11 GB of memory free, a run needs 12 GB", l.full())
}

// Memory that cannot be read lets the run in, and the log says it once per
// series of failures.
func TestLoop_UnreadableMemoryIsLoggedOnce(t *testing.T) {
	l := newLoop(t, (&scriptHub{folders: map[string]bool{}}).mock(t))
	core, logs := observer.New(zap.WarnLevel)
	l.Log = zap.New(core)
	var fail error
	l.Doctor.FreeMemGB = func() (float64, error) { return 20, fail }

	fail = errors.New("vm_stat: not found")
	for range 3 {
		require.Empty(t, l.full(), "the runner still takes work")
	}
	require.Equal(t, 1, logs.Len(), "once, not on every pass")
	require.Contains(t, logs.All()[0].Message, "free memory could not be read")
	require.Equal(t, "vm_stat: not found", logs.All()[0].ContextMap()["error"])

	fail = nil
	require.Empty(t, l.full())
	require.Equal(t, 1, logs.Len())

	fail = errors.New("vm_stat: not found")
	require.Empty(t, l.full())
	require.Equal(t, 2, logs.Len(), "a new series of failures is said again")
}

func TestDoctor_MemoryLineSaysItCouldNotRead(t *testing.T) {
	cfg := &Config{DataDir: t.TempDir(), MaxRuns: 1, MinFreeGB: 1}
	d := fakeDoctor(100, nil)
	d.FreeMemGB = func() (float64, error) { return 0, errors.New("vm_stat: not found") }
	c := d.memory(cfg)
	require.Equal(t, model.CheckWarn, c.Level)
	require.Equal(t, "free memory could not be read, runs start without this check: vm_stat: not found", c.Detail)
	require.False(t, Failed([]model.Check{c}))
}
