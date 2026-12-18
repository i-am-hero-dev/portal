package runnercli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"iamhero.dev/internal/runner/model"
)

// DefaultMinFreeMemGB is the memory a run needs before the runner leases
// it: an auto run starts the agent VM (4 GB) and then a verify VM (8 GB).
// Two runs on a 36 GB Mac already used with Docker, browsers and editors
// pushed the machine into swap and made macOS kill other programs, so the
// runner waits instead of starting a run the machine cannot hold.
const DefaultMinFreeMemGB = 12

// MinFreeMem is the free memory the runner keeps before it takes a run
// (unset = DefaultMinFreeMemGB).
func (c *Config) MinFreeMem() int {
	if c.MinFreeMemGB > 0 {
		return c.MinFreeMemGB
	}
	return DefaultMinFreeMemGB
}

// freeMemGB returns the memory the system can hand out now, in GB.
func freeMemGB() (float64, error) {
	if runtime.GOOS == "darwin" {
		return darwinFreeMemGB()
	}
	return linuxFreeMemGB("/proc/meminfo")
}

// darwinFreeMemGB uses kern.memorystatus_level: the percentage of memory
// macOS counts as available (free, inactive and purgeable pages), the same
// number its memory-pressure logic acts on. Plain "free pages" is always
// near zero on macOS because it keeps file cache in memory.
func darwinFreeMemGB() (float64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "sysctl", "-n", "kern.memorystatus_level", "hw.memsize").Output()
	if err != nil {
		return 0, fmt.Errorf("sysctl memory: %w", err)
	}
	f := strings.Fields(string(out))
	if len(f) != 2 {
		return 0, fmt.Errorf("sysctl memory: unexpected output %q", out)
	}
	pct, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0, fmt.Errorf("memorystatus_level: %w", err)
	}
	total, err := strconv.ParseFloat(f[1], 64)
	if err != nil {
		return 0, fmt.Errorf("hw.memsize: %w", err)
	}
	avail := total * pct / 100 / (1 << 30)
	// memorystatus_level counts memory macOS could free, but not what it has
	// already pushed to swap: with 8 of 9 GB swap used it still said 24 %
	// (8.6 GB), the runner started a VM, and the VM was swapped out and froze
	// in go build. Swapped-out memory has to come back first, so it is
	// subtracted from what a run can get.
	swap, err := exec.CommandContext(ctx, "sysctl", "-n", "vm.swapusage").Output()
	if err != nil {
		return 0, fmt.Errorf("sysctl swap: %w", err)
	}
	used, err := swapUsedGB(string(swap))
	if err != nil {
		return 0, err
	}
	return math.Max(0, avail-used), nil
}

// swapUsedGB reads the "used = 5676.56M" field of sysctl vm.swapusage.
func swapUsedGB(out string) (float64, error) {
	_, rest, ok := strings.Cut(out, "used = ")
	if !ok {
		return 0, fmt.Errorf("vm.swapusage: unexpected output %q", out)
	}
	field, _, _ := strings.Cut(rest, " ")
	mb, err := strconv.ParseFloat(strings.TrimSuffix(field, "M"), 64)
	if err != nil {
		return 0, fmt.Errorf("vm.swapusage used: %w", err)
	}
	return mb / 1024, nil
}

// linuxFreeMemGB reads MemAvailable, the kernel's own estimate of what can
// be given out without swapping.
func linuxFreeMemGB(path string) (float64, error) {
	f, err := os.Open(path) //nolint:gosec // fixed path
	if err != nil {
		return 0, fmt.Errorf("open meminfo: %w", err)
	}
	defer f.Close() //nolint:errcheck // read-only file
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok || k != "MemAvailable" {
			continue
		}
		kb, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 64)
		if err != nil {
			return 0, fmt.Errorf("MemAvailable: %w", err)
		}
		return kb / (1 << 20), nil
	}
	if err := sc.Err(); err != nil {
		return 0, fmt.Errorf("read meminfo: %w", err)
	}
	return 0, errors.New("meminfo has no MemAvailable")
}

// memory is the doctor line for free memory: a warning, not a failure,
// because it changes minute to minute; while it is low the runner waits
// rather than taking a run, and this line on Settings → Runners says why.
func (d *Doctor) memory(cfg *Config) model.Check {
	c := model.Check{Name: "memory"}
	if d.FreeMemGB == nil {
		c.Level, c.Detail = model.CheckOK, "not checked"
		return c
	}
	free, err := d.FreeMemGB()
	if err != nil {
		c.Level, c.Detail = model.CheckWarn, err.Error()
		return c
	}
	c.Level, c.Detail = model.CheckOK, fmt.Sprintf("%.0f GB of memory free, a run needs %d GB", math.Floor(free), cfg.MinFreeMem())
	if free < float64(cfg.MinFreeMem()) {
		c.Level, c.Fix = model.CheckWarn, "runs wait: close VMs, Docker containers or apps you do not need, or lower minFreeMemGB in "+mustConfigPath()
	}
	return c
}
