package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Refreshing the shared Linux Go cache. Each run starts from a copy of it
// (agent_gocache.go), so a cache left at an old commit makes every run
// rebuild what changed since. The runner refreshes it only from trusted
// code: the default branch (origin/HEAD) of a mirror, which runs never push to (they push
// hero/ branches and open pull requests). Output of a run never goes back
// into it.
//
// The build runs in the agent image without network, writing into a copy of
// the shared cache; when the box ran, the copy replaces it by two renames,
// so a run copying the cache at that moment gets the old or the new one (or,
// in the worst case, a failed copy, which it already treats as "start
// empty").
//
// Packages that fail to compile do not stop the swap: Go writes each cache
// entry whole, the code is the owner's default branch, and the packages
// that did compile still save the next run their build time (a repo that
// needs cgo, like one using libvips, never builds fully in the box). Only a
// box that did not run (Docker or the image missing, killed) keeps the old
// cache.

// warmGoCacheGB caps the warm-up box, like a run's agent box.
const warmGoCacheGB = 4

// cacheWarmer refreshes the shared cache; build is the box step (a field so
// tests replace Docker).
type cacheWarmer struct {
	dataDir string
	// build compiles the source tree in src with GOCACHE=cache and
	// GOTMPDIR=tmp; a non-nil error means the cache is not swapped in.
	build      func(ctx context.Context, src, cache, tmp string) error
	movedAside func() // tests: between the two renames of the swap
}

// warmState is the last default-branch commit warmed per mirror, stored in
// gocache/warmed.json so a restart does not warm again.
type warmState map[string]string

// warmRef is the mirror's default branch: mirrors fetch into
// refs/remotes/origin/* and set origin/HEAD (mirror.go); their own HEAD
// points at nothing.
const warmRef = "refs/remotes/origin/HEAD"

// WarmGoCache refreshes the shared cache from every Go mirror whose default
// branch moved since the last warm-up. ctx ends when a run needs the memory of
// the box (Loop.stopWarm): nothing is swapped in then.
func (w *Workspace) WarmGoCache(ctx context.Context) []MirrorResult {
	cw := &cacheWarmer{dataDir: w.Cfg.DataDir, build: dockerWarmBuild(w.Cfg.DataDir, goModCache(ctx))}
	mirrors, err := filepath.Glob(filepath.Join(w.Cfg.DataDir, "mirrors", "github.com", "*", "*.git"))
	if err != nil || len(mirrors) == 0 {
		return nil
	}
	// A box that stayed behind may still write into the folder of the warm-up.
	if err := removeWarmBox(ctx, w.Cfg.DataDir); err != nil {
		// Without Docker there is no box; else one may be there, so a run that waits is warned.
		return []MirrorResult{{Reason: trimReason("Go cache warm-up not begun: " + err.Error()), BoxStays: !errors.Is(err, exec.ErrNotFound)}}
	}
	return cw.warm(ctx, mirrors)
}

func (cw *cacheWarmer) warm(ctx context.Context, mirrors []string) []MirrorResult {
	statePath := filepath.Join(cw.dataDir, "gocache", "warmed.json")
	state := warmState{}
	if b, err := os.ReadFile(statePath); err == nil { //nolint:gosec // the runner's own state file
		_ = json.Unmarshal(b, &state) //nolint:errcheck // a broken file only means warming again
	}
	var out []MirrorResult
	for _, m := range mirrors {
		if ctx.Err() != nil {
			break
		}
		head, err := Git(ctx, m, "rev-parse", "--verify", "--quiet", warmRef+"^{commit}")
		head = strings.TrimSpace(head)
		if err != nil || head == "" || state[m] == head {
			continue
		}
		if _, err := Git(ctx, m, "cat-file", "-e", warmRef+":go.mod"); err != nil {
			if ctx.Err() != nil {
				break // a stopped git says nothing about the repo
			}
			state[m] = head // not a Go repo at this commit: nothing to warm
			continue
		}
		if err := cw.warmOne(ctx, m); err != nil {
			if errors.Is(err, errBoxStays) {
				// The box may still write into the folder: no other mirror is built.
				out = append(out, MirrorResult{Mirror: m, Reason: trimReason(err.Error()), BoxStays: true})
				break
			}
			if ctx.Err() != nil {
				break // stopped, not failed
			}
			// Not recorded: the next upkeep tries the same commit again.
			// Compile errors never get here (the box script ignores them),
			// so this is Docker, the image or the disk, which may recover.
			out = append(out, MirrorResult{Mirror: m, Reason: trimReason("Go cache warm-up failed: " + err.Error())})
			continue
		}
		state[m] = head
		out = append(out, MirrorResult{Mirror: m, Done: true, Reason: "Go cache warmed at " + head[:min(7, len(head))]})
	}
	if b, err := json.Marshal(state); err == nil {
		if err := os.WriteFile(statePath, b, 0o600); err != nil {
			out = append(out, MirrorResult{Reason: "Go cache warm-up state not saved: " + err.Error()})
		}
	}
	return out
}

// warmOne builds the mirror's default branch into a copy of the shared
// cache and swaps the copy in when the box ran.
func (cw *cacheWarmer) warmOne(ctx context.Context, mirror string) error {
	base := filepath.Join(cw.dataDir, "gocache", "warm")
	if err := os.RemoveAll(base); err != nil {
		return err
	}
	defer os.RemoveAll(base) //nolint:errcheck // made fresh next time
	src, cache, tmp := filepath.Join(base, "src"), filepath.Join(base, "build"), filepath.Join(base, "tmp")
	for _, d := range []string{src, tmp} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	// #nosec G204 -- the mirror path is the runner's own; passed as an
	// argument, never inside the script text.
	if out, err := exec.CommandContext(ctx, "sh", "-c", `git --git-dir="$1" archive "$3" | tar -x -C "$2"`, "sh", mirror, src, warmRef).CombinedOutput(); err != nil {
		return fmt.Errorf("export the default branch: %w: %s", err, strings.TrimSpace(string(out)))
	}
	shared := sharedGoCache(cw.dataDir)
	if err := copyCache(ctx, shared, cache); err != nil {
		return err
	}
	if err := cw.build(ctx, src, cache, tmp); err != nil {
		return err
	}
	// A stop that came first wins over a box that ran to its end. From here on
	// the swap finishes, and the run that asked waits for it.
	if err := ctx.Err(); err != nil {
		return err
	}
	old := shared + ".old"
	_ = os.RemoveAll(old) //nolint:errcheck // a leftover from a crash
	if err := os.Rename(shared, old); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("move the old cache aside: %w", err)
	}
	if cw.movedAside != nil {
		cw.movedAside()
	}
	if err := os.Rename(cache, shared); err != nil {
		_ = os.Rename(old, shared) //nolint:errcheck // put the old one back
		return fmt.Errorf("swap the new cache in: %w", err)
	}
	return os.RemoveAll(old)
}

// copyCache clones the shared cache to dst (APFS clone on macOS), or makes
// an empty dst when there is no shared cache yet.
func copyCache(ctx context.Context, shared, dst string) error {
	if _, err := os.Stat(shared); err != nil {
		return os.MkdirAll(dst, 0o700)
	}
	args := []string{"-cR"}
	if runtime.GOOS != "darwin" {
		args = []string{"-R"}
	}
	// #nosec G204 -- both paths are made by the runner from its config.
	if out, err := exec.CommandContext(ctx, "cp", append(args, shared, dst)...).CombinedOutput(); err != nil {
		return fmt.Errorf("copy the shared cache: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// dockerWarmBuild compiles the tree and its tests in the agent image: no
// network, the host module cache read-only, the cache copy writable. Go's
// compile errors are not an error here (see the file comment); the script
// exits 0 after both steps, so a non-zero exit means the box itself failed.
func dockerWarmBuild(dataDir, modCache string) func(ctx context.Context, src, cache, tmp string) error {
	return func(ctx context.Context, src, cache, tmp string) error {
		args := []string{
			"run", "--rm", "--name", warmBoxName(dataDir), "--network", "none", "-u", hostUser(), "--memory", fmt.Sprintf("%dg", warmGoCacheGB), "--oom-score-adj", checkOOMScore,
			"-v", src + ":/src:ro", "-v", cache + ":/gocache", "-v", tmp + ":/gotmp", "-w", "/src",
			"-e", "GOCACHE=/gocache", "-e", "GOTMPDIR=/gotmp", "-e", "HOME=/gotmp",
		}
		if modCache != "" {
			args = append(args, "-v", modCache+":"+agentModCache+":ro")
		}
		args = append(args, "--entrypoint", "sh", AgentImage, "-c", `go build ./... >/dev/null 2>&1; go test -count=1 -run '^$' ./... >/dev/null 2>&1; exit 0`)
		out, err := endBox(ctx, func(ctx context.Context) ([]byte, error) {
			// #nosec G204 -- fixed image and script; paths are the runner's own.
			return exec.CommandContext(ctx, "docker", args...).CombinedOutput()
		}, func() error { return removeWarmBox(ctx, dataDir) }, warmBoxAsk, warmBoxGiveUp)
		if err != nil {
			return fmt.Errorf("build in the box: %w: %s", err, lastLines(string(out), 5))
		}
		return nil
	}
}
