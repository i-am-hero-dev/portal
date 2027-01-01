package sessionrelay

import (
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The runner before this version kept a waiting end without the thread's data.
// Until the daemon gives the data nobody knows whether the folder is served, so
// the hub hears nothing of a thread the daemon holds.
func TestCodex_LoadedAgainWithNothingKnown(t *testing.T) {
	cases := map[string]struct {
		folders []string
		closed  bool // it closes before its data came
		want    string
	}{
		"every folder":    {want: "codex-t1 Stop"},
		"its folder":      {folders: []string{"/w/t1"}, want: "codex-t1 Stop"},
		"another folder":  {folders: []string{"/other"}, want: "codex-t1 SessionEnd"},
		"it closes again": {folders: []string{"/w/t1"}, closed: true, want: "codex-t1 SessionEnd"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			d := refusedEnd(t, http.StatusServiceUnavailable)
			d.forgetData()
			d.runner()
			d.r.Codex.Cwds = tc.folders
			d.list("t1")
			d.unlisted(true)
			d.hub.refuseEnd = 0
			told := len(d.hub.events)
			d.poll()
			d.poll()
			assert.Empty(t, d.hub.events[told:])
			assert.Empty(t, d.hub.asked, "no messages are taken for it")

			d.unlisted(false)
			if tc.closed {
				d.list()
			}
			d.poll()
			if tc.closed {
				assert.Empty(t, d.hub.events[told:], "one answer without it confirms nothing")
				d.anHourLater()
			}
			d.poll()
			assert.Equal(t, []string{tc.want}, d.hub.events[told:])
		})
	}
}

// forgetData leaves only the fact of the end in the state file.
func (d *codexDesk) forgetData() {
	d.t.Helper()
	raw, err := os.ReadFile(d.state)
	require.NoError(d.t, err)
	var kept map[string]any
	require.NoError(d.t, json.Unmarshal(raw, &kept))
	kept["codex"] = map[string]any{"codex-t1": map[string]any{"Ended": true}}
	raw, err = json.Marshal(kept)
	require.NoError(d.t, err)
	require.NoError(d.t, os.WriteFile(d.state, raw, 0o600))
}

// A thread that moved is known by its new folder after a restart too.
func TestCodex_MovedThreadIsKeptWithItsFolder(t *testing.T) {
	d := newCodexDesk(t)
	d.fc.mu.Lock()
	d.fc.cwd["t1"] = "/w/moved"
	d.fc.mu.Unlock()
	d.poll()

	d.runner()
	d.r.Codex.Cwds = []string{"/w/moved"}
	d.unlisted(true)
	d.poll()
	assert.Zero(t, d.ends())
}

// The daemon holds the thread again, and before it said anything else of it, it
// restarts, or the runner does, or both. The old end is void: a new one needs a
// new proof.
func TestCodex_RestartBetweenLoadAndMetadata(t *testing.T) {
	for name, tc := range map[string]struct {
		stored  bool // the state file has the thread's data, with an old folder
		runner  bool // a new runner after the daemon restarted
		gone    bool // its terminal is closed meanwhile
		folders []string
		want    []string
	}{
		"folder limit":              {folders: []string{"/w/moved"}, want: []string{"codex-t1 Stop"}},
		"no limit":                  {want: []string{"codex-t1 Stop"}},
		"and the runner":            {runner: true, folders: []string{"/w/moved"}, want: []string{"codex-t1 Stop"}},
		"old folder is not served":  {stored: true, folders: []string{"/w/moved"}, want: []string{"codex-t1 Stop"}},
		"old folder and the runner": {stored: true, runner: true, folders: []string{"/w/moved"}, want: []string{"codex-t1 Stop"}},
		"its terminal is closed":    {gone: true, folders: []string{"/w/moved"}, want: []string{"codex-t1 SessionEnd"}},
	} {
		t.Run(name, func(t *testing.T) {
			d := refusedEnd(t, http.StatusServiceUnavailable)
			if !tc.stored {
				d.forgetData()
			}
			start := func() {
				d.runner()
				d.r.Codex.Cwds = tc.folders
			}
			start()
			d.fc.mu.Lock()
			d.fc.cwd["t1"] = "/w/moved"
			d.fc.mu.Unlock()
			d.list("t1")
			d.unlisted(true)
			d.hub.refuseEnd = 0
			told := len(d.hub.events)
			d.poll()
			d.restartDaemon()
			if tc.runner {
				start()
			}
			d.poll()
			if tc.gone {
				d.terminals = nil
			}
			for range 2 {
				d.anHourLater()
				d.poll()
			}
			if !tc.gone {
				assert.Empty(t, d.hub.events[told:], "its terminal runs, its folder is not known")
				assert.Empty(t, d.hub.asked)
				d.list("t1")
				d.poll()
				d.unlisted(false)
				d.poll()
				assert.Equal(t, []string{"codex-t1"}, d.hub.asked)
			}
			assert.Equal(t, tc.want, slices.Compact(d.hub.events[told:]))
		})
	}
}
