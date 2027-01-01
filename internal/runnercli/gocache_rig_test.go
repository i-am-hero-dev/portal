package runnercli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

const gb = int64(1) << 30

// cacheRig is a machine with a limit of 20 GB whose cache was <dir>/build. The files are
// sparse: they have a size and take no space.
type cacheRig struct {
	*goCacheFolders
	t        *testing.T
	was      string
	settings string
	now      time.Time
	ps       map[string]string // the builds that run, by pid
	made     int
}

func newCacheRig(t *testing.T) *cacheRig {
	t.Helper()
	dir := realPath(t.TempDir())
	r := &cacheRig{t: t, was: filepath.Join(dir, "build"), settings: filepath.Join(t.TempDir(), "go", "env"), now: utc.Now().Truncate(time.Second), ps: map[string]string{}}
	require.NoError(t, os.MkdirAll(filepath.Dir(r.settings), 0o750))
	require.NoError(t, os.WriteFile(r.settings, []byte("GOFLAGS=-trimpath\nGOCACHE="+r.was+"\nGOPROXY=direct\n"), 0o600))
	r.cache(r.was)
	r.goCacheFolders = r.runner(dir, 20*gb, filepath.Join(t.TempDir(), "host.json"))
	return r
}

// runner is one that has just started.
func (r *cacheRig) runner(dir string, limit int64, file string) *goCacheFolders {
	return &goCacheFolders{
		dir: dir, limit: limit, file: file,
		env: func(context.Context) (goEnv, error) {
			return goEnv{set: r.value(), cache: r.current(), file: r.settings}, nil
		},
		users: cacheUsers{list: r.processes}, stay: cacheStay,
	}
}

func (r *cacheRig) restart() { r.goCacheFolders = r.runner(r.dir, r.limit, r.file) }

func (r *cacheRig) processes(context.Context) (string, error) {
	out := "    1     0 Tue Dec  1 08:00:00 2026     /sbin/launchd\n"
	for _, line := range r.ps {
		out += line
	}
	return out, nil
}

// build starts a build at that moment; env is what follows its arguments.
func (r *cacheRig) build(pid string, at time.Time, env string) {
	r.ps[pid] = r.lineAt(pid, at, env)
}

func (r *cacheRig) line(pid, env string) string { return r.lineAt(pid, r.now, env) }

func (r *cacheRig) lineAt(pid string, at time.Time, env string) string {
	return pid + " 1 " + at.Local().Format("Mon Jan _2 15:04:05 2006") + " /opt/go/bin/go test ./... HOME=/home/alice " + env + "\n"
}

// current is the folder of a build that begins now.
func (r *cacheRig) current() string {
	if v := r.value(); v != "" {
		return v
	}
	return "/nowhere/go-build"
}

func (r *cacheRig) value() string {
	v, err := (&goSetting{file: r.settings}).get()
	require.NoError(r.t, err)
	return v
}

// set is the owner's go env -w.
func (r *cacheRig) set(v string) {
	require.NoError(r.t, (&goSetting{file: r.settings}).put(r.value(), v))
}

// cache makes a folder a Go build cache.
func (r *cacheRig) cache(dir string) {
	goCacheFile(r.t, filepath.Join(dir, "README"), 0, 0)
	require.NoError(r.t, os.WriteFile(filepath.Join(dir, "README"), []byte(goCacheMark), 0o600))
}

// write adds an entry to a folder, last used age before now.
func (r *cacheRig) write(folder string, size int64, age time.Duration) string {
	r.t.Helper()
	name := fmt.Sprintf("%02x%062x-d", r.made%256, r.made)
	r.made++
	path := filepath.Join(folder, name[:2], name)
	require.NoError(r.t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(r.t, os.WriteFile(path, nil, 0o600))
	require.NoError(r.t, os.Truncate(path, size))
	at := r.now.Add(-age)
	require.NoError(r.t, os.Chtimes(path, at, at))
	return path
}

// step looks some time later.
func (r *cacheRig) step(after time.Duration) cacheLook {
	r.t.Helper()
	l, err := r.tryStep(after)
	require.NoError(r.t, err)
	return l
}

// tryStep is a step that may fail. The time that a look takes counts too, as it does in
// the code: on a slow disk that is many seconds.
func (r *cacheRig) tryStep(after time.Duration) (cacheLook, error) {
	r.now = r.now.Add(after)
	elapsed := utc.Stopwatch()
	l, err := r.look(r.t.Context(), 0, r.now)
	r.now = r.now.Add(elapsed().Truncate(time.Second))
	return l, err
}

// in is the same entry in another folder.
func in(folder, entry string) string {
	return filepath.Join(folder, filepath.Base(filepath.Dir(entry)), filepath.Base(entry))
}

func (r *cacheRig) numbered(n int) string {
	return filepath.Join(r.dir, cacheBuilds, fmt.Sprint(n))
}

func (r *cacheRig) setting() string {
	text, err := os.ReadFile(r.settings)
	require.NoError(r.t, err)
	return strings.ReplaceAll(string(text), r.dir, "DIR")
}

// wentAway: nothing of the cache is left, at most an empty one for those who have the path.
func (r *cacheRig) wentAway(path string, why ...any) {
	r.t.Helper()
	empty, err := isEmptyCache(path)
	if !errors.Is(err, fs.ErrNotExist) {
		require.NoError(r.t, err)
		assert.True(r.t, empty, why...)
	}
}

// onDisk adds up all files of the runner's folders, one with several names once.
func (r *cacheRig) onDisk() (size int64) {
	seen := map[uint64]bool{}
	for _, root := range []string{r.was, filepath.Join(r.dir, cacheBuilds)} {
		err := filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if id := info.Sys().(*syscall.Stat_t).Ino; !seen[id] { //nolint:errcheck // on every system of the runner
				seen[id] = true
				size += info.Size()
			}
			return nil
		})
		if !errors.Is(err, fs.ErrNotExist) {
			require.NoError(r.t, err)
		}
	}
	return size
}
