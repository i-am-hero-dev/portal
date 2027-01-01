package runnercli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
)

// Which folder of the Go build cache a running build uses. It has opened it when it began
// and stays with it to its end, wherever GOCACHE points meanwhile.

// settingRead is the most a go command takes from its start to reading GOCACHE.
const settingRead = 10 * time.Second

var (
	// goBuilders are the programs that read the Go build cache.
	goBuilders = []string{"go", "compile", "link", "asm", "cgo", "vet"}
	// goReaders ask go commands for files in the cache and read them when those have ended.
	goReaders = []string{"golangci-lint", "staticcheck", "govulncheck", "mockery"}
	// goBuilt matches a program that go run or go tool has built and started.
	goBuilt = regexp.MustCompile(`/go-build[0-9]+/|/[0-9a-f]{64}-d/`)
	// psLine begins a process in the list: pid, parent, start. A command or its
	// environment can go over several lines.
	psLine = regexp.MustCompile(`^ *([0-9]+) +([0-9]+) +[A-Z][a-z]{2} ([A-Z][a-z]{2}) +([0-9]+) ([0-9:]{8}) ([0-9]{4}) +(.*)`)
	// givenCache is a GOCACHE in an environment, up to the next variable.
	givenCache = regexp.MustCompile(`(?:^| )GOCACHE=(/.*?)(?: [A-Za-z_][A-Za-z0-9_]*=|$)`)
)

// cacheUser is a build that runs.
type cacheUser struct {
	pid, name string
	// began can be long before the build: a shell that becomes a go command keeps its
	// start. seen is when the runner first saw it as a build.
	began, seen time.Time
	// cache is the GOCACHE it was given, "" = it took the setting of `go env -w`.
	cache string
	// reads: one of goReaders. The go commands it starts can come at any time.
	reads bool
}

// uses: the build may have opened this folder.
func (u *cacheUser) uses(f *cacheFolder) bool {
	if u.cache != "" {
		return realPath(u.cache) == realPath(f.Path)
	}
	return (u.reads || !f.Since.After(u.seen.Add(settingRead))) && (f.Until.IsZero() || !f.Until.Before(u.began))
}

// cacheUsers remembers when each build was first seen.
type cacheUsers struct {
	list  func(ctx context.Context) (string, error)
	known map[string]time.Time // pid and start
	// named are the folders that any running program has as GOCACHE: a build that it starts
	// takes them.
	named map[string]bool
}

// now returns the builds that run.
func (c *cacheUsers) now(ctx context.Context, now time.Time) ([]cacheUser, error) {
	out, err := c.list(ctx)
	if err != nil {
		return nil, err
	}
	users, err := parseCacheUsers(out)
	if err != nil {
		return nil, err
	}
	c.named = map[string]bool{}
	for line := range strings.Lines(out) {
		for _, path := range givenCaches(line) {
			c.named[realPath(path)] = true
		}
	}
	known := map[string]time.Time{}
	for i := range users {
		u := &users[i]
		key := u.pid + u.began.String()
		u.seen = now
		if first, ok := c.known[key]; ok {
			u.seen = first
		}
		known[key] = u.seen
	}
	c.known = known
	return users, nil
}

// listProcesses lists the running commands with their environment, as far as the system
// shows it.
func listProcesses(ctx context.Context) (string, error) {
	flags := "-axEww"
	if runtime.GOOS == "linux" {
		flags = "axeww"
	}
	cmd := exec.CommandContext(ctx, "ps", flags, "-o", "pid=,ppid=,lstart=,command=")
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("list processes: %w", err)
	}
	if !psLine.Match(out) {
		return "", errors.New("list processes: ps answered in another form")
	}
	return string(out), nil
}

// parseCacheUsers finds the builds in a list of listProcesses. A go run or go tool whose
// program has started is none: it only waits for that program's end.
func parseCacheUsers(processes string) ([]cacheUser, error) {
	var users []cacheUser
	started, waiting := map[string]bool{}, map[string]bool{}
	mine := false // the lines belong to a build
	for line := range strings.Lines(processes) {
		m := psLine.FindStringSubmatch(line)
		if m == nil {
			if mine {
				users[len(users)-1].given(line)
			}
			continue
		}
		mine = false
		command := strings.Fields(m[7])
		if len(command) == 0 {
			continue
		}
		name, built := filepath.Base(command[0]), goBuilt.MatchString(command[0])
		if built {
			started[m[2]] = true
		}
		reads := slices.Contains(goReaders, name)
		if !reads && (built || !slices.Contains(goBuilders, name)) {
			continue
		}
		at, err := psTime(strings.Join(m[3:7], " "), time.Local)
		if err != nil {
			return nil, fmt.Errorf("start of a build: %w", err)
		}
		if name == "go" && len(command) > 1 && (command[1] == "run" || command[1] == "tool") {
			waiting[m[1]] = true
		}
		users, mine = append(users, cacheUser{pid: m[1], name: name, began: at, reads: reads}), true
		users[len(users)-1].given(line)
	}
	return slices.DeleteFunc(users, func(u cacheUser) bool { return waiting[u.pid] && started[u.pid] }), nil
}

// psTime reads a start such as "Dec 29 01:00:00 2026". In the hour that the clock goes
// through twice it is the earlier one.
func psTime(text string, zone *time.Location) (time.Time, error) {
	at, err := time.ParseInLocation("Jan 2 15:04:05 2006", text, zone)
	if hour := at.Add(-time.Hour); err == nil && hour.Format(time.DateTime) == at.Format(time.DateTime) {
		at = hour
	}
	return at, err
}

// given reads the GOCACHE out of a line. The environment comes after the arguments, so the
// last one counts.
func (u *cacheUser) given(line string) {
	if all := givenCaches(line); len(all) > 0 {
		u.cache = all[len(all)-1]
	}
}

func givenCaches(line string) (paths []string) {
	for line = strings.TrimRight(line, "\n"); ; {
		m := givenCache.FindStringSubmatchIndex(line)
		if m == nil {
			return paths
		}
		paths = append(paths, line[m[2]:m[3]])
		line = line[m[3]:]
	}
}

// hold tells whether one of the builds uses the folder, and notes the oldest that does.
func (l *cacheLook) hold(f *cacheFolder, users []cacheUser) bool {
	held := false
	for i := range users {
		if u := &users[i]; u.uses(f) {
			held = true
			l.older(u)
		}
	}
	return held
}

func (l *cacheLook) older(u *cacheUser) {
	if l.oldest == nil || u.began.Before(l.oldest.began) {
		l.oldest = u
	}
}
