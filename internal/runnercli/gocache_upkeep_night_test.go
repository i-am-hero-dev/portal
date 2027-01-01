//go:build night

package runnercli

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

// The order of use rests on what Go does with the time of an entry. This is the real Go: it
// renews the entries that a move has set back when it uses them.
func TestGoRenewsAMarkedEntry(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("builds a package from an empty cache")
	}
	r := newCacheRig(t)
	mod := demoModule(t, "package demo\n")
	require.NoError(t, os.WriteFile(filepath.Join(mod, "a.go"), []byte("package demo\n\nconst A = 1\n"), 0o600))
	build := func() {
		cmd := exec.CommandContext(t.Context(), "go", "build", "./...")
		cmd.Dir, cmd.Env = mod, append(os.Environ(), "GOCACHE="+r.current(), "GOFLAGS=", "GOWORK=off")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}
	build()
	r.write(r.was, 13*gb, time.Hour) // the cache moves on
	r.now = utc.Now()
	require.Equal(t, "1", r.step(0).movedTo)
	times := func() (renewed, back int) {
		_, err := eachCacheFile(t.Context(), r.current(), func(f cacheFile) error {
			if f.entry && time.Since(f.used) < time.Hour {
				renewed++
			} else if f.entry {
				back++
			}
			return nil
		})
		require.NoError(t, err)
		return renewed, back
	}
	renewed, back := times()
	assert.Zero(t, renewed)
	assert.Positive(t, back)
	build()
	renewed, _ = times()
	assert.Positive(t, renewed, "a use shows")
}
