package runnercli

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// clock is a fake time a test moves by hand.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }
func newClock() *clock               { return &clock{t: time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)} }
func dueIDs(t *testing.T, l *Ledger) []string {
	t.Helper()
	rs, err := l.Due(24 * time.Hour)
	require.NoError(t, err)
	ids := []string{}
	for _, r := range rs {
		ids = append(ids, r.ID)
	}
	return ids
}

// registered registers and fails the test when the ledger refuses.
func registered(t *testing.T, l *Ledger, kind, key, creator, holder string) string {
	t.Helper()
	id, err := l.Register(kind, key, creator, holder)
	require.NoError(t, err)
	return id
}

func registerErr(_ string, err error) error { return err }

const day = 24 * time.Hour

const cleaner = "pid:900"

var (
	tmpKey = filepath.Join(realTemp(), "deploy-drill.1") // never made
	tmpID  = ResourceID("tempdir", tmpKey)
)

// realTemp is the temp folder without links on the way (macOS has one), as a key has it.
func realTemp() string {
	dir, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		panic(err)
	}
	return dir
}

func reserve(t *testing.T, l *Ledger, id string) string {
	t.Helper()
	token, err := l.Reserve(id, day, cleaner)
	require.NoError(t, err)
	return token
}

func TestLedger_IdleStartsAtTheLastRelease(t *testing.T) {
	c := newClock()
	l := NewLedger(t.TempDir(), c.now)
	registered(t, l, "tempdir", tmpKey, "run-1", "run-1")
	require.NoError(t, l.Acquire(tmpID, "session-2"))
	c.add(time.Hour)
	require.NoError(t, l.Release(tmpID, "run-1"))
	c.add(3 * time.Hour)
	require.NoError(t, l.Release(tmpID, "session-2")) // T
	c.add(23*time.Hour + 59*time.Minute)
	assert.Empty(t, dueIDs(t, l), "23h59 after the last release")
	c.add(time.Minute)
	assert.Equal(t, []string{tmpID}, dueIDs(t, l), "24h after it")

	require.NoError(t, l.Acquire(tmpID, "run-3"))
	assert.Empty(t, dueIDs(t, l), "taken again")
	c.add(time.Hour)
	require.NoError(t, l.Release(tmpID, "run-3"))
	c.add(23 * time.Hour)
	assert.Empty(t, dueIDs(t, l), "the idle time began again at this release")
	c.add(time.Hour)
	assert.Equal(t, []string{tmpID}, dueIDs(t, l))

	registered(t, l, "tempdir", tmpKey, "run-1", "run-4") // "made again at the same path"
	require.NoError(t, l.Release(tmpID, "run-4"))
	assert.Empty(t, dueIDs(t, l), "a new use starts the time anew")
}

func TestLedger_AHolderAfterTheScanWins(t *testing.T) {
	c := newClock()
	l := NewLedger(t.TempDir(), c.now)
	registered(t, l, "tempdir", tmpKey, "run-1", "run-1")
	require.NoError(t, l.Release(tmpID, "run-1"))
	c.add(25 * time.Hour)
	require.Equal(t, []string{tmpID}, dueIDs(t, l), "the cleaner's scan")
	require.NoError(t, l.Acquire(tmpID, "run-2"), "a run takes it before the reservation")
	assert.Empty(t, reserve(t, l, tmpID), "nothing is removed")
	require.NoError(t, l.Release(tmpID, "run-2"), "and lets it go before the reservation")
	assert.Empty(t, reserve(t, l, tmpID), "its release started the idle time again")

	c.add(25 * time.Hour)
	token := reserve(t, l, tmpID)
	require.NotEmpty(t, token)
	require.ErrorIs(t, l.Acquire(tmpID, "run-3"), ErrReserved)
	require.ErrorIs(t, registerErr(l.Register("tempdir", tmpKey, "run-3", "run-3")), ErrReserved)
	require.ErrorIs(t, l.Unreserve(tmpID, "another", "x"), ErrNotReserved, "only its own reservation")
	require.NoError(t, l.Unreserve(tmpID, token, "rm: permission denied"))
	require.NoError(t, l.Acquire(tmpID, "run-3"), "given back")
	require.NoError(t, l.Release(tmpID, "run-3"))
	c.add(25 * time.Hour)
	assert.Empty(t, dueIDs(t, l), "a failed removal is not tried again on its own")
}

// Two cleaners, also of two processes (two Ledgers on one file), reserve the same
// resource at once: exactly one gets it, and only the winner's token records the removal.
func TestLedger_TwoCleanersReserveOnce(t *testing.T) {
	dir, c := t.TempDir(), newClock()
	a := NewLedger(dir, c.now)
	registered(t, a, "tempdir", tmpKey, "run-1", "run-1")
	require.NoError(t, a.Release(tmpID, "run-1"))
	c.add(25 * time.Hour)
	b := &Ledger{file: Registry{path: a.file.path, mu: &sync.Mutex{}}, now: c.now} // another process: its own mutex, the same flock
	var wg sync.WaitGroup
	tokens := make([]string, 2)
	for i, l := range []*Ledger{a, b} {
		wg.Go(func() {
			token, err := l.Reserve(tmpID, day, cleaner)
			assert.NoError(t, err)
			tokens[i] = token
		})
	}
	wg.Wait()
	require.NotEqual(t, tokens[0] == "", tokens[1] == "", "one of them")
	loser, winner := tokens[0], tokens[1]
	if winner == "" {
		loser, winner = winner, loser
	}
	require.ErrorIs(t, a.Removed(tmpID, loser), ErrNotReserved)
	require.NoError(t, b.Removed(tmpID, winner))
	rs, err := a.List()
	require.NoError(t, err)
	assert.Empty(t, rs)
}

func TestLedger_SurvivesARestart(t *testing.T) {
	dir, c := t.TempDir(), newClock()
	l := NewLedger(dir, c.now)
	registered(t, l, "tempdir", tmpKey, "run-1", "run-1")
	registered(t, l, "worktree", filepath.Join(realTemp(), "hero-7"), "run-2", "run-2")
	c.add(time.Hour)
	require.NoError(t, l.Release(tmpID, "run-1"))
	gone := ResourceID("container", "3f2a")
	registered(t, l, "container", "3f2a", "run-3", "run-3")
	require.NoError(t, l.Release(gone, "run-3"))
	c.add(25 * time.Hour)
	token := reserve(t, l, gone)
	require.NotEmpty(t, token)
	before, err := l.List()
	require.NoError(t, err)

	again := NewLedger(dir, c.now)
	after, err := again.List()
	require.NoError(t, err)
	assert.Equal(t, before, after)
	assert.Equal(t, []string{"run-2"}, after[1].Holders)
	require.NoError(t, again.Removed(gone, token), "the cleaner goes on after the restart")
}

// A folder is never removed while something inside it or around it is in use, and one
// folder named two ways is one entry.
func TestLedger_OneFolderOneEntry(t *testing.T) {
	c := newClock()
	dir := t.TempDir()
	real, err := filepath.EvalSymlinks(dir)
	require.NoError(t, err)
	link := filepath.Join(t.TempDir(), "via")
	require.NoError(t, os.Symlink(real, link))
	l := NewLedger(t.TempDir(), c.now)
	registered(t, l, "tempdir", filepath.Join(real, "x"), "run-1", "run-1")
	registered(t, l, "tempdir", filepath.Join(link, "x"), "run-2", "run-2")
	rs, err := l.List()
	require.NoError(t, err)
	require.Len(t, rs, 1)
	assert.Equal(t, []string{"run-1", "run-2"}, rs[0].Holders)

	registered(t, l, "tempdir", real, "run-3", "run-3")
	require.NoError(t, l.Release(ResourceID("tempdir", real), "run-3"))
	c.add(25 * time.Hour)
	assert.Empty(t, reserve(t, l, ResourceID("tempdir", real)), "a held folder is inside it")

	for _, bad := range []string{"", "x/y", "/a/../b", "/a/", "/", "..", "a.b"} {
		assert.Error(t, registerErr(l.Register("tempdir", bad, "run-1", "run-1")), "%q", bad)
	}
}

func TestSafePath(t *testing.T) {
	root := t.TempDir()
	root, err := filepath.EvalSymlinks(root) // macOS: /var is a link to /private/var
	require.NoError(t, err)
	outside := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "ok"), 0o700))
	require.NoError(t, os.Symlink(outside, filepath.Join(root, "link")))
	require.NoError(t, os.Symlink(outside, filepath.Join(root, "door")))
	for path, refused := range map[string]bool{
		filepath.Join(root, "ok"):            false,
		filepath.Join(root, "link"):          true, // a symlink
		filepath.Join(root, "door", "x"):     true, // through a link out of root
		outside:                              true, // outside root
		"relative/ok":                        true,
		root + "/ok/../../etc":               true, // not clean
		root:                                 true, // root itself
		filepath.Join(root, "ok-not-made-y"): false,
	} {
		err := SafePath(path, root)
		assert.Equal(t, refused, err != nil, "%s: %v", path, err)
	}
}
