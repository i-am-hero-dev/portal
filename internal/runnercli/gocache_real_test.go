//go:build night

package runnercli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

// The real Go builds without a break while the cache moves on at every look, with a limit
// that lets it keep next to nothing. No build ever misses an entry it has found.
func TestGoCacheFolders_RealBuilds(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("runs the real go some times")
	}
	r := newCacheRig(t)
	r.limit, r.stay = 32<<10, 0
	r.users.list = func(ctx context.Context) (string, error) { // not the builds of others on this machine
		all, err := listProcesses(ctx)
		mine := ""
		for line := range strings.Lines(all) {
			if strings.Contains(line, "GOENV="+r.settings) {
				mine += line
			}
		}
		return mine, err
	}
	mod := demoModule(t, "package demo\n")
	for n := range 2 {
		dir := filepath.Join(mod, fmt.Sprint("p", n))
		require.NoError(t, os.Mkdir(dir, 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "a.go"), []byte("package p\n\nconst A = 1\n"), 0o600))
	}
	ctx, stop := context.WithTimeout(t.Context(), 2*time.Minute) // a slow disk needs one of them
	defer stop()
	var wg sync.WaitGroup
	var builds [2]int
	for w := range builds {
		wg.Go(func() {
			for ; ctx.Err() == nil; builds[w]++ {
				cmd := exec.CommandContext(t.Context(), "go", "build", "./...")
				cmd.Dir = mod
				cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + mod, "TMPDIR=" + os.TempDir(), "GOENV=" + r.settings, "GOWORK=off", "GOTOOLCHAIN=local"}
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Errorf("build: %v: %s", err, out)
					return
				}
			}
		})
	}
	moves, removed := 0, 0
	for ctx.Err() == nil {
		l, err := r.look(t.Context(), 0, utc.Now())
		if !assert.NoError(t, err) {
			break
		}
		if l.movedTo != "" {
			moves++
		}
		removed += len(l.removed)
		if moves >= 3 && removed >= 2 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	stop()
	wg.Wait()
	t.Logf("%v builds, %d moves, %d folders removed", builds, moves, removed)
	assert.GreaterOrEqual(t, moves, 3)
	assert.GreaterOrEqual(t, removed, 2)
}
