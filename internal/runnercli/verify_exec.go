package runnercli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// VerifyResult is one verify pass over a repo folder.
type VerifyResult struct {
	Pass   bool
	Errors int
	// Report is the failed commands with the tail of their output: what the
	// agent gets back on its next try.
	Report string
}

// maxFeedback caps the output of one failed command kept for the agent.
const maxFeedback = 6000

// verifier runs a plan. Env is the host the runner is on.
type verifier struct {
	// CacheDir holds the verify build caches between runs (never the
	// host's own GOCACHE: the agent's code writes to it).
	CacheDir string
	// ModCache is the host's Go module cache, mounted read-only.
	ModCache string
	// Out gets every command, its exit code and output for the run log.
	Out func(string)
	// exec is swapped in tests; nil = run the command for real.
	exec func(ctx context.Context, p *VerifyPlan, cmd string) (string, int, error)
	// RunID names the browser check's containers (HERO-303).
	RunID string
	// Shots collects the browser check's screenshots of the last verify.
	Shots []string
	// docker is swapped in tests; nil = the docker CLI.
	docker func(ctx context.Context, args ...string) (string, int, error)
	// Runtime is SandboxDocker (shares the box's memory) or SandboxApple (a VM per command).
	Runtime string
	Avoid   []string // hosts whose addresses the check's network must not take
}

// run does, in this order: generate; the protected-file check (after
// generate, so code run by generate cannot swap a protected file in unseen —
// HERO-285 review); the commit of what generate changed (never a protected
// file); then the commands. A command that cannot be started at all (no
// container image, no shell) or a cancelled context is an error: the run
// then stops instead of blaming the agent.
func (v *verifier) run(ctx context.Context, p *VerifyPlan) (VerifyResult, error) {
	v.say("── verify %s: %s, %s\n", filepath.Base(p.Folder), p.Label(), p.Where)
	res := VerifyResult{Pass: true}
	if err := v.preflight(ctx, p); err != nil {
		return res, err
	}
	v.fillModCache(ctx, p)
	var before map[string]string
	if len(p.Generate) > 0 {
		var err error
		if before, err = cleanStatus(ctx, p); err != nil {
			return res, err
		}
	}
	var rep strings.Builder
	if err := v.commands(ctx, p, p.Generate, &res, &rep); err != nil {
		return res, err
	}
	generated := res.Pass
	changed, err := changedProtected(ctx, p)
	if err != nil {
		return res, err
	}
	if len(changed) > 0 {
		res.Pass = false
		res.Errors += len(changed)
		rep.WriteString(protectReport(changed))
		v.say("── protected files changed: %s\n", strings.Join(changed, ", "))
	}
	if len(p.Generate) > 0 && generated {
		n, err := commitGenerated(ctx, p, before)
		if err != nil {
			return res, err
		}
		if n > 0 {
			v.say("── committed %d generated file(s)\n", n)
		}
	}
	if err := v.commands(ctx, p, p.Commands, &res, &rep); err != nil {
		return res, err
	}
	// The browser check only on green code: a build that fails has nothing
	// to show, and its errors come first (HERO-303).
	if p.Browser != nil && res.Pass {
		found, err := v.browserCheck(ctx, p)
		if err != nil {
			return res, err
		}
		if len(found) > 0 {
			res.Pass = false
			res.Errors += len(found)
			fmt.Fprintf(&rep, "$ (runner) browser check of the running app (%s)\n%s\n", browserHow(p.Browser), tail(strings.Join(found, "\n"), maxFeedback))
		}
	}
	res.Report = rep.String()
	return res, nil
}

// commands runs cmds in order, adding failures to res and rep.
func (v *verifier) commands(ctx context.Context, p *VerifyPlan, cmds []string, res *VerifyResult, rep *strings.Builder) error {
	for _, c := range cmds {
		out, code, err := v.one(ctx, p, c)
		if err != nil {
			return fmt.Errorf("verify %q: %w", c, err)
		}
		v.say("$ %s\n%s[exit %d]\n", c, out, code)
		if code != 0 {
			res.Pass = false
			res.Errors += countErrors(out, code)
			fmt.Fprintf(rep, "$ %s (exit %d)\n%s\n", c, code, tail(out, maxFeedback))
		}
	}
	return nil
}

// preflight checks that the container image is on this runner, so a
// missing image is the runner's error, not a red verify for the agent.
func (v *verifier) preflight(ctx context.Context, p *VerifyPlan) error {
	if p.Where != WhereContainer || v.exec != nil {
		return nil
	}
	out, err := exec.CommandContext(ctx, v.box(), "image", "inspect", p.Image).CombinedOutput() //nolint:gosec // fixed binary; image from the owner's recipe or template
	if err != nil {
		return fmt.Errorf("verify image %s is not on this runner (build or pull it): %s", p.Image, strings.TrimSpace(tail(string(out), 300)))
	}
	return nil
}

func (v *verifier) one(ctx context.Context, p *VerifyPlan, c string) (string, int, error) { //nolint:gocritic // output, exit code, error
	timeout := verifyTimeoutOr(p.Timeout)
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if v.exec != nil {
		out, code, err := v.exec(cctx, p, c)
		if err == nil && ctx.Err() != nil {
			err = ctx.Err()
		}
		return out, code, err
	}
	var cmd *exec.Cmd
	if p.Where == WhereHost {
		cmd = exec.CommandContext(cctx, "sh", "-c", c) //nolint:gosec // the repo owner's recipe command, opted into host
		killWholeGroup(cmd)
		cmd.Dir = p.Folder
		cmd.Env = append(os.Environ(), "GOFLAGS=-buildvcs=false", "GOCACHE="+filepath.Join(v.CacheDir, "host-go-build"), "HERO_OUT="+p.OutDir, envTierTests+"="+p.TierTests)
	} else {
		if err := os.MkdirAll(v.cacheFor(p), 0o700); err != nil {
			return "", 0, err
		}
		name := verifyVMName(v.RunID)
		cmd = exec.CommandContext(cctx, v.box(), v.containerArgs(p, c, name)...) //nolint:gosec // fixed binary, args built here
		removeBoxOnCancel(cmd, v.box(), name)
	}
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return buf.String(), 0, nil
	case ctx.Err() != nil: // the run was stopped, not the command slow
		return "", 0, ctx.Err()
	case cctx.Err() != nil:
		return buf.String() + "\n(timed out after " + timeout.String() + ")\n", 124, nil
	case errors.As(err, &ee):
		return buf.String(), ee.ExitCode(), nil
	}
	return "", 0, err
}

// containerArgs: no network, the repo folder read-write at /work, the
// module cache read-only, the build cache in the runner's own folder.
func (v *verifier) containerArgs(p *VerifyPlan, c, name string) []string {
	// Docker and Apple container take the same flags here except progress,
	// DNS (Docker has none without a network) and the CPU count.
	cpus := "--cpus"
	args := []string{"run", "--rm", "--name", name, "--network", "none"}
	if v.Runtime == SandboxApple {
		cpus = "-c"
		args = append(args, "--progress", "none", "--no-dns")
	} else {
		// With no network the container's own name is not in /etc/hosts,
		// and every lookup of it waits out the DNS timeout: git does one
		// per clone or push, 5 s each, which made the runner's own tests
		// take minutes. A fixed name that resolves locally.
		args = append(args, "--hostname", "verify", "--add-host", "verify:127.0.0.1", "--oom-score-adj", checkOOMScore)
	}
	args = append(args,
		// An init as PID 1 reaps orphans: without it a command run as PID 1
		// (sh execs a single command) leaves zombies, and tests that wait for
		// a killed child to vanish fail (seen on HERO-279's verify).
		"--init",
		// The default VM (4 CPUs, 1 GB) takes minutes to build a real repo.
		cpus, "8", "-m", "8G",
		// The host user, not root: the folders stay the runner's own, and
		// tests that rely on file permissions behave as on the host.
		"-u", strconv.Itoa(os.Getuid())+":"+strconv.Itoa(os.Getgid()),
		"--mount", "type=bind,source="+p.Folder+",target=/work",
		"--mount", "type=bind,source="+v.cacheFor(p)+",target=/cache/go-build",
		"-w", "/work",
		"-e", "GOCACHE=/cache/go-build", "-e", "GOFLAGS=-buildvcs=false", "-e", "GOPROXY=off", "-e", "GOSUMDB=off",
		"-e", "GOLANGCI_LINT_CACHE=/cache/go-build/lint", "-e", "HOME=/tmp", "-e", envTierTests+"="+p.TierTests,
	)
	if v.ModCache != "" {
		args = append(args, "--mount", "type=bind,source="+v.ModCache+",target=/go/pkg/mod,readonly",
			"-e", "GOMODCACHE=/go/pkg/mod")
	}
	if p.OutDir != "" { // a skill's check reads the result (HERO-314)
		args = append(args, "--mount", "type=bind,source="+p.OutDir+",target=/out,readonly", "-e", "HERO_OUT=/out")
	}
	return append(args, p.Image, "sh", "-c", c)
}

func (v *verifier) say(format string, a ...any) {
	if v.Out != nil {
		v.Out(fmt.Sprintf(format, a...))
	}
}

// cacheFor is the build cache of one repo: agent code writes to it, so it
// is never shared with another repo's runs.
func (v *verifier) cacheFor(p *VerifyPlan) string {
	return filepath.Join(v.CacheDir, filepath.Base(p.Folder), "go-build")
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}

// verifyTimeoutOr is the plan's timeout or the default (tests build plans
// by hand).
func verifyTimeoutOr(d time.Duration) time.Duration {
	if d <= 0 {
		return defaultVerifyTimeout
	}
	return d
}
