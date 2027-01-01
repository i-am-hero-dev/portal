package sessionrelay

import (
	"context"
	"fmt"
	"math"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	// codexCommand matches a process started as codex, from any folder, or as a
	// release binary, which is named after its system.
	codexCommand = regexp.MustCompile(`^(?:/.*?/|\S*/)?codex(?:-(?:x86_64|aarch64)\S*)?(?: |$)`)
	// codexServer matches the arguments of a server. A prompt may hold the same
	// words, so only the start counts.
	codexServer = regexp.MustCompile(`^(?:app-server(?: -| daemon\b|$)|mcp-server\b)`)
)

// behindProxy is the age of a proxy to the daemon: a terminal of another machine
// may be behind it, and that one is older than any proxy it opened.
const behindProxy = time.Duration(math.MaxInt64)

// codexTerminals tells how long each process runs that may hold a thread for a
// person: every codex but the servers. One that is counted by mistake only keeps
// a session open for longer.
func codexTerminals(ctx context.Context) ([]time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, probeWait)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-axo", "etime=,command=").Output()
	if err != nil {
		return nil, fmt.Errorf("list processes: %w", err)
	}
	return terminalAges(string(out))
}

func terminalAges(ps string) ([]time.Duration, error) {
	var ages []time.Duration
	for line := range strings.Lines(ps) {
		etime, command, _ := strings.Cut(strings.TrimSpace(line), " ")
		command = strings.TrimSpace(command)
		name := codexCommand.FindString(command)
		args := strings.TrimSpace(command[len(name):])
		if name == "" || codexServer.MatchString(args) {
			continue
		}
		if strings.HasPrefix(args, "app-server proxy") {
			ages = append(ages, behindProxy)
			continue
		}
		age, err := parseEtime(etime)
		if err != nil {
			return nil, err
		}
		ages = append(ages, age)
	}
	return ages, nil
}

// parseEtime reads the elapsed time of ps: [[days-]hours:]minutes:seconds.
func parseEtime(s string) (time.Duration, error) {
	days, clock, ok := strings.Cut(s, "-")
	if !ok {
		days, clock = "0", s
	}
	total, err := strconv.Atoi(days)
	if err != nil {
		return 0, fmt.Errorf("elapsed time %q: %w", s, err)
	}
	parts := strings.Split(clock, ":")
	if len(parts) == 2 {
		parts = append([]string{"0"}, parts...)
	}
	if len(parts) != 3 {
		return 0, fmt.Errorf("elapsed time %q is not [[days-]hours:]minutes:seconds", s)
	}
	for i, unit := range []int{24, 60, 60} {
		n, convErr := strconv.Atoi(parts[i])
		if convErr != nil {
			return 0, fmt.Errorf("elapsed time %q: %w", s, convErr)
		}
		total = total*unit + n
	}
	return time.Duration(total) * time.Second, nil
}

func (l *CodexLink) terminals(ctx context.Context) ([]time.Duration, error) {
	if l.Terminals != nil {
		return l.Terminals(ctx)
	}
	return codexTerminals(ctx)
}
