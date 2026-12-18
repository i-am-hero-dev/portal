package runnercli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// fillModCache downloads the Go modules of p's repo into the host's module
// cache before a container verify. The container gets that cache read-only
// and has no network, so a module the host never fetched (any repo the
// owner has not built on this machine lately) fails every go command with
// "read-only file system". go mod download only fetches and checks sums,
// it runs no code from the repo; GOTOOLCHAIN=local keeps a toolchain line
// in go.mod from fetching and starting another Go. A failure is only
// logged: the verify then reports what is missing.
func (v *verifier) fillModCache(ctx context.Context, p *VerifyPlan) {
	if p.Where != WhereContainer || v.exec != nil || v.ModCache == "" {
		return
	}
	if _, err := os.Stat(filepath.Join(p.Folder, "go.mod")); err != nil { //nolint:gosec // the run folder the runner made, not user input
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "mod", "download")
	cmd.Dir = p.Folder
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GOFLAGS=-mod=mod")
	if out, err := cmd.CombinedOutput(); err != nil {
		v.say("-- go mod download on the host failed: %s\n", strings.TrimSpace(tail(string(out), 300)))
	}
}
