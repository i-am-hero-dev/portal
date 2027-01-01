package runnercli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/pkg/utc"
)

// goCacheFile writes a file of size bytes that was last used age ago.
func goCacheFile(t *testing.T, path string, size int, age time.Duration) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(t, os.WriteFile(path, make([]byte, size), 0o600))
	at := utc.Now().Add(-age)
	require.NoError(t, os.Chtimes(path, at, at))
	return path
}

// goEntry is the path Go gives an entry whose hash starts with shard.
func goEntry(dir, shard, kind string) string {
	return filepath.Join(dir, shard, strings.Repeat(shard, 32)+"-"+kind)
}

func newGoCache(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "README"), []byte(goCacheMark+" from the Go build system.\n"), 0o600))
	return dir
}

func TestSweepGoBuildTmp(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	for name, age := range map[string]time.Duration{
		"go-build1": 3 * time.Hour, "go-build2": time.Hour, "go-build3": 30 * time.Hour,
		"go-build-mine": 30 * time.Hour, "other": 30 * time.Hour,
	} {
		goCacheFile(t, filepath.Join(tmp, name, "b001", "x"), 1, age)
		at := utc.Now().Add(-age)
		require.NoError(t, os.Chtimes(filepath.Join(tmp, name), at, at))
	}
	// Named as a build, but it holds more than Go puts there.
	goCacheFile(t, filepath.Join(tmp, "go-build4", "b001", "x"), 1, 30*time.Hour)
	goCacheFile(t, filepath.Join(tmp, "go-build4", "notes.txt"), 1, 30*time.Hour)
	old := utc.Now().Add(-30 * time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(tmp, "go-build4"), old, old))
	gone, err := sweepGoBuildTmp(tmp, "/tmp/go-build3/b001/x.test -test.v\n", utc.Now())
	require.NoError(t, err)
	assert.Equal(t, []string{"go-build1"}, gone)
	left, err := os.ReadDir(tmp)
	require.NoError(t, err)
	assert.Len(t, left, 5)

	gone, err = sweepGoBuildTmp("", "", utc.Now())
	require.NoError(t, err)
	assert.Empty(t, gone)
}

// The Go settings are the test's own: the runner of this machine may look after its cache.
func TestUpkeepHostGoCache_OffWithZero(t *testing.T) {
	for name, tc := range map[string]struct {
		cache string // GOCACHE of the machine
		runs  bool
	}{
		"no GOCACHE is set":                   {},
		"GOCACHE is a folder of the owner":    {cache: "build"},
		"it is a numbered folder: given back": {cache: filepath.Join(cacheBuilds, "2"), runs: true},
		"a numbered folder of something else": {cache: filepath.Join("others", "2")},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			settings := filepath.Join(dir, "env")
			if tc.cache != "" {
				require.NoError(t, os.WriteFile(settings, []byte("GOCACHE="+filepath.Join(dir, tc.cache)+"\n"), 0o600))
			}
			t.Setenv("GOENV", settings)
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			off := 0
			done := upkeepHostGoCache(ctx, &Config{GoCacheGB: &off, DataDir: t.TempDir()}, zap.NewNop())
			select {
			case <-done:
				assert.False(t, tc.runs, "the upkeep has to go on until the folder is given back")
			default:
				assert.True(t, tc.runs, "the upkeep must not run")
			}
			stop()
			<-done
		})
	}
}

func TestConfig_GoCacheLimit(t *testing.T) {
	t.Parallel()
	for body, want := range map[string]int{`{}`: 20, `{"goCacheGB":100}`: 100, `{"goCacheGB":0}`: 0} {
		var c Config
		require.NoError(t, json.Unmarshal([]byte(body), &c))
		assert.Equal(t, want, c.goCacheLimit(), body)
		again, err := json.Marshal(&c)
		require.NoError(t, err)
		var saved Config
		require.NoError(t, json.Unmarshal(again, &saved))
		assert.Equal(t, want, saved.goCacheLimit(), "saved by the runner and read again: %s", body)
	}
}
