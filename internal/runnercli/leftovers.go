package runnercli

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"time"

	"go.uber.org/zap"
)

// Names and labels that mark the VMs and containers of a runner. A freshly
// started runner has no run, so one of its own that is still there was left
// when it crashed, panicked or was killed by launchd mid-teardown; each can
// hold 4-8 GB of memory until someone removes it by hand.
const (
	// sandboxLabel is the label claude-agent-go puts on the agent VM, its
	// gateway and network; the value is the sandbox name (agentName).
	sandboxLabel = "cag.sandbox"
	// ownSandbox prefixes the sandbox names this runner gives (agentName).
	ownSandbox = "iamhero-"
	// checkPrefix names the browser check's Docker containers and networks.
	checkPrefix = "iamhero-check-"
)

// cmdOutput runs a fixed probe command and returns its output; tests replace it.
type cmdOutput func(ctx context.Context, name string, args ...string) (string, error)

func execOutput(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).Output() //nolint:gosec // fixed binaries, names read from the runtime's own listing
	return string(out), err
}

// appleObject is the part of `container ls` / `container network ls` JSON
// the sweep reads.
type appleObject struct {
	ID            string `json:"id"`
	Configuration struct {
		Labels map[string]string `json:"labels"`
	} `json:"configuration"`
}

// ownApple tells whether a runner made this Apple container object.
func ownApple(o appleObject) bool {
	return strings.HasPrefix(o.ID, verifyVMPrefix) || strings.HasPrefix(o.Configuration.Labels[sandboxLabel], ownSandbox)
}

// sweepUnowned removes the VMs, containers and networks that a crash of this
// runner left behind: those of its own runs, except the protected ones. What
// another runner on the machine started is not touched. It is called once by
// Serve before any lease, so it never touches a live run. Errors are logged,
// not returned: a missing runtime (no Docker, no Apple container) is normal.
func sweepUnowned(ctx context.Context, run cmdOutput, log *zap.Logger, runs []string, protected []keeperOwner) (removed []string) {
	if len(runs) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	rm := func(what string, args ...string) {
		if _, err := run(ctx, args[0], args[1:]...); err != nil {
			log.Warn("remove leftover", zap.String("what", what), zap.Error(err))
			return
		}
		removed = append(removed, what)
	}
	// VMs first: a network cannot go while a VM is attached to it.
	for _, kind := range [][]string{{"ls", "-a"}, {"network", "ls"}} {
		out, err := run(ctx, "container", append(kind, "--format", "json")...)
		if err != nil {
			continue
		}
		var list []appleObject
		if err := json.Unmarshal([]byte(out), &list); err != nil {
			log.Warn("container listing", zap.Error(err))
			continue
		}
		for _, o := range list {
			if !ownApple(o) || !ofRuns(runs, o.ID, o.Configuration.Labels[sandboxLabel]) || keeperOwns(protected, o.ID, o.Configuration.Labels[sandboxLabel]) {
				continue
			}
			if kind[0] == "network" {
				rm("container network "+o.ID, "container", "network", "rm", o.ID)
			} else {
				rm("container "+o.ID, "container", "rm", "-f", o.ID)
			}
		}
	}
	// docker ps names its column Names, docker network ls Name. Verify
	// containers (iamhero-verify-*) run in Docker too and can hold 8 GB
	// each after a crash, so they are swept with the browser check's.
	for _, prefix := range []string{checkPrefix, verifyVMPrefix} {
		for _, kind := range [][]string{{"ps", "-a", "--format", "{{.Names}}"}, {"network", "ls", "--format", "{{.Name}}"}, {"volume", "ls", "--format", "{{.Name}}"}} {
			out, err := run(ctx, "docker", append(kind, "--filter", "name=^"+prefix)...)
			if err != nil {
				continue
			}
			for _, n := range strings.Fields(out) {
				if !strings.HasPrefix(n, prefix) || !ofRuns(runs, n, "") || keeperOwns(protected, n, "") { // the filter is a substring match on some versions
					continue
				}
				if kind[0] != "ps" {
					rm("docker "+kind[0]+" "+n, "docker", kind[0], "rm", n)
				} else {
					rm("docker "+n, "docker", "rm", "-f", "-v", n) // with the volumes that have no name
				}
			}
		}
	}
	return removed
}
