package sessionrelay

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPi_NotAllowedAnyMore(t *testing.T) {
	dir := piEnv(t, "/w/s-a")
	newFakePi(t, dir, 801, "s-a", false, "ok")
	hub := newFakeHub(t, nil)
	r := piRelay(t, hub, dir)
	require.NoError(t, r.Once(context.Background()))
	require.NoError(t, os.Remove(r.Pi.allowFile()))
	require.NoError(t, r.Once(context.Background()))
	assert.Equal(t, []string{""}, hub.closedAt)
}

// away takes the file of a Pi session away, as Pi does when it stops or reloads,
// and gives a func that puts it back.
func away(t *testing.T, dir string, pid int) (back func()) {
	t.Helper()
	file := filepath.Join(dir, strconv.Itoa(pid)+".json")
	raw, err := os.ReadFile(file) //nolint:gosec // test temp dir
	require.NoError(t, err)
	require.NoError(t, os.Remove(file))
	return func() { require.NoError(t, os.WriteFile(file, raw, 0o600)) }
}

// However long the file is away, or the runner did not look: the process runs.
func TestPi_AReloadIsNoEnd(t *testing.T) {
	dir := piEnv(t, "/w")
	newFakePi(t, dir, 802, "s-a", false, "ok")
	hub := newFakeHub(t, nil)
	r := piRelay(t, hub, dir)
	require.NoError(t, r.Once(context.Background()))
	back := away(t, dir, 802)
	for range 3 {
		was := r.Pi.ann.seen["pi-s-a"]
		was.at = was.at.Add(-time.Hour)
		r.Pi.ann.seen["pi-s-a"] = was
		require.NoError(t, r.Once(context.Background()))
	}
	assert.Equal(t, []string{"pi-s-a Stop"}, hub.events)
	back()
	require.NoError(t, r.Once(context.Background()))
	assert.Equal(t, []string{"pi-s-a Stop", "pi-s-a Stop"}, hub.events, "served again")

	away(t, dir, 802)
	require.NoError(t, r.Once(context.Background()))
	require.Len(t, hub.events, 2)
	r.Alive = func(int) bool { return false }
	require.NoError(t, r.Once(context.Background()))
	assert.Len(t, hub.closedAt, 1, "the process is gone now")
	assert.Empty(t, r.Pi.pids)
}

func TestPi_EndsAtOnce(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, dir string, r *Relay){
		"its process is gone": func(t *testing.T, dir string, r *Relay) {
			away(t, dir, 803)
			r.Alive = func(int) bool { return false }
		},
		"the process has another session": func(t *testing.T, dir string, _ *Relay) {
			require.NoError(t, os.Remove(filepath.Join(dir, "803.sock")))
			newFakePi(t, dir, 803, "s-b", false, "ok")
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := piEnv(t, "/w")
			newFakePi(t, dir, 803, "s-a", false, "ok")
			hub := newFakeHub(t, nil)
			r := piRelay(t, hub, dir)
			require.NoError(t, r.Once(context.Background()))
			before := stamp(r.Pi.heldAt["pi-s-a"])
			change(t, dir, r)
			require.NoError(t, r.Once(context.Background()))
			assert.Contains(t, hub.events, "pi-s-a SessionEnd")
			assert.Equal(t, []string{before}, hub.closedAt, "claims from before the look that found it")
			assert.Greater(t, hub.checkedAt[0], before)
		})
	}
}

// A last event of the session comes in after the look: the hub drops the end, and
// the next look tells it again.
func TestPi_ADroppedEndIsToldAgain(t *testing.T) {
	dir := piEnv(t, "/w")
	newFakePi(t, dir, 804, "s-a", false, "ok")
	hub := newFakeHub(t, nil)
	r := piRelay(t, hub, dir)
	require.NoError(t, r.Once(context.Background()))
	away(t, dir, 804)
	r.Alive = func(int) bool { return false }
	hub.dropEnds = 1
	for range 3 {
		require.NoError(t, r.Once(context.Background()))
	}
	require.Len(t, hub.closedAt, 2)
	assert.NotEmpty(t, hub.closedAt[0])
	assert.Equal(t, hub.closedAt[0], hub.closedAt[1], "the last look that found it")
	assert.Greater(t, hub.checkedAt[1], hub.closedAt[1], "looked again")
}

// One session in two processes: one quits while the other reloads.
func TestPi_OpenInTwoProcesses(t *testing.T) {
	dir := piEnv(t, "/w")
	newFakePi(t, dir, 805, "s-a", false, "ok")
	newFakePi(t, dir, 806, "s-a", false, "ok")
	hub := newFakeHub(t, nil)
	r := piRelay(t, hub, dir)
	require.NoError(t, r.Once(context.Background()))
	away(t, dir, 805)
	away(t, dir, 806)
	running := map[int]bool{805: true}
	r.Alive = func(pid int) bool { return running[pid] }
	require.NoError(t, r.Once(context.Background()))
	require.NoError(t, r.Once(context.Background()))
	assert.Empty(t, hub.closedAt)
	delete(running, 805)
	require.NoError(t, r.Once(context.Background()))
	assert.Len(t, hub.closedAt, 1)
}

// The session is opened again in another process, which claims and then reloads. A
// look may see that process or not: the new claim is never of the closed one.
func TestPi_BackBetweenLooks(t *testing.T) {
	for name, seen := range map[string]bool{"a look sees it": true, "no look sees it": false} {
		t.Run(name, func(t *testing.T) {
			dir := piEnv(t, "/w")
			newFakePi(t, dir, 807, "s-a", false, "ok")
			hub := newFakeHub(t, nil)
			r := piRelay(t, hub, dir)
			require.NoError(t, r.Once(context.Background()))
			found := stamp(hub.time)
			away(t, dir, 807)
			running := map[int]bool{808: true}
			r.Alive = func(pid int) bool { return running[pid] }
			newFakePi(t, dir, 808, "s-a", false, "ok") // from here on it can claim
			if seen {
				require.NoError(t, r.Once(context.Background()))
			}
			back := away(t, dir, 808)
			require.NoError(t, r.Once(context.Background()))
			require.NoError(t, r.Once(context.Background()))
			if seen {
				assert.Empty(t, hub.closedAt, "808 may show it again")
				return
			}
			require.Len(t, hub.closedAt, 1)
			assert.Less(t, hub.closedAt[0], found)
			back()
			require.NoError(t, r.Once(context.Background()))
			assert.Equal(t, "pi-s-a Stop", hub.events[len(hub.events)-1], "served again")
		})
	}
}
