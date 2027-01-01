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

	"go.uber.org/zap"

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

// vmStat is run by its full path: launchd may give the runner another PATH.
const vmStat = "/usr/bin/vm_stat"

// darwinFreeMemGB is the memory macOS can give out without swapping, read
// from vm_stat.
func darwinFreeMemGB() (float64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, vmStat).Output()
	if err != nil {
		return 0, fmt.Errorf("vm_stat: %w", err)
	}
	return darwinAvailableGB(string(out))
}

// darwinAvailableGB adds up the pages in vm_stat output that macOS can hand
// out at once: free ones, file cache (dropped, read again later) and
// purgeable ones. It is the counterpart of MemAvailable on Linux, but an upper
// bound: file cache also holds the code of running programs, and macOS gives no
// number for the part it needs to keep.
//
// Two other numbers look right and are not. kern.memorystatus_level also
// counts the memory of running programs, which has to be compressed or
// swapped out first: a VM started on that promise froze in go build. Used
// swap says what was pushed out at some time, not what is short now: a Mac
// can keep 30 GB of an idle program there for days and have room for a run.
func darwinAvailableGB(out string) (float64, error) {
	_, rest, ok := strings.Cut(out, "page size of ")
	if !ok {
		return 0, errors.New("vm_stat: no page size")
	}
	field, _, _ := strings.Cut(rest, " ")
	pageSize, err := strconv.ParseFloat(field, 64)
	if err != nil {
		return 0, fmt.Errorf("vm_stat page size: %w", err)
	}
	var pages float64
	for _, name := range []string{"Pages free", "File-backed pages", "Pages purgeable"} {
		n, err := vmStatPages(out, name)
		if err != nil {
			return 0, err
		}
		pages += n
	}
	return pages * pageSize / (1 << 30), nil
}

// vmStatPages reads one "Pages free:   155178." line of vm_stat.
func vmStatPages(out, name string) (float64, error) {
	_, rest, ok := strings.Cut(out, "\n"+name+":")
	if !ok {
		return 0, fmt.Errorf("vm_stat: no %q", name)
	}
	line, _, _ := strings.Cut(rest, "\n")
	n, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(line), "."), 64)
	if err != nil {
		return 0, fmt.Errorf("vm_stat %s: %w", name, err)
	}
	return n, nil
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
		c.Level, c.Detail = model.CheckWarn, "free memory could not be read, runs start without this check: "+err.Error()
		return c
	}
	c.Level, c.Detail = model.CheckOK, fmt.Sprintf("%.0f GB of memory free, a run needs %d GB", math.Floor(free), cfg.MinFreeMem())
	if free < float64(cfg.MinFreeMem()) {
		c.Level, c.Fix = model.CheckWarn, "runs wait: close VMs, Docker containers or apps you do not need, or lower minFreeMemGB in "+mustConfigPath()
	}
	return c
}

// lowMemory says that free memory is under the limit, or "". Memory that
// cannot be read does not stop the work: the log says so when the readings
// start to fail, not on every pass, and the doctor's memory line shows it.
func (l *Loop) lowMemory() string {
	if l.Doctor.FreeMemGB == nil {
		return ""
	}
	free, err := l.Doctor.FreeMemGB()
	if err != nil {
		if !l.memUnread {
			l.Log.Warn("free memory could not be read, taking work without this check", zap.Error(err))
		}
		l.memUnread = true
		return ""
	}
	l.memUnread = false
	free = l.withBoxMemory(free)
	if free < float64(l.Cfg.MinFreeMem()) {
		return fmt.Sprintf("%.0f GB of memory free, a run needs %d GB", math.Floor(free), l.Cfg.MinFreeMem())
	}
	return ""
}
