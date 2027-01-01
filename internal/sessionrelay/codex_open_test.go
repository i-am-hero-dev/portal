package sessionrelay

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// codexDesk is a machine with thread t1 open in one terminal.
type codexDesk struct {
	t     *testing.T
	fc    *fakeCodex
	hub   *fakeHub
	r     *Relay
	sock  string
	state string

	terminals []time.Duration // how long each terminal runs
	psErr     error
}

func newCodexDesk(t *testing.T) *codexDesk {
	t.Helper()
	d := &codexDesk{t: t, terminals: []time.Duration{100 * time.Hour}, state: filepath.Join(t.TempDir(), "relay-state.json")}
	d.fc, d.sock = newFakeCodex(t, map[string]string{"t1": "idle"})
	d.hub = newFakeHub(t, nil)
	d.runner()
	d.poll()
	require.Equal(t, []string{"codex-t1 Stop"}, d.hub.events)
	d.hub.asked = nil
	return d
}

// runner starts a runner on the files of the one before.
func (d *codexDesk) runner() {
	d.r = codexRelay(d.t, d.hub, d.sock, true)
	d.r.StatePath = d.state
	d.r.Codex.Terminals = func(context.Context) ([]time.Duration, error) { return d.terminals, d.psErr }
}

func (d *codexDesk) poll() {
	d.t.Helper()
	require.NoError(d.t, d.r.Once(context.Background()))
}

// restartDaemon breaks the connection; the new daemon lists no thread yet.
func (d *codexDesk) restartDaemon() {
	d.t.Helper()
	d.list()
	if c := d.r.Codex.conn; c != nil {
		c.Close()
		<-c.Done()
	}
}

func (d *codexDesk) list(ids ...string) {
	d.fc.mu.Lock()
	defer d.fc.mu.Unlock()
	d.fc.threads = map[string]string{}
	for _, id := range ids {
		d.fc.threads[id] = "idle"
	}
}

// anHourLater lets time pass: what was seen, told and looked at gets older.
func (d *codexDesk) anHourLater() {
	o := &d.r.Codex.open
	for _, k := range o.known {
		k.seenAt = k.seenAt.Add(-time.Hour)
	}
	for sid, since := range o.held {
		if !since.IsZero() {
			o.held[sid] = since.Add(-time.Hour)
		}
	}
	o.looked = o.looked.Add(-time.Hour)
	for sid, a := range d.r.Codex.ann.seen {
		a.at = a.at.Add(-time.Hour)
		d.r.Codex.ann.seen[sid] = a
	}
}

func (d *codexDesk) ended() bool {
	for _, e := range d.hub.events {
		if e == "codex-t1 SessionEnd" {
			return true
		}
	}
	return false
}

// The terminal joins the new daemon hours later: until then its session stays
// open and says why it takes no messages.
func TestCodex_SlowRejoinKeepsTheSession(t *testing.T) {
	d := newCodexDesk(t)
	d.restartDaemon()
	d.poll()
	assert.Len(t, d.hub.events, 1, "a short absence says nothing")
	for range 5 {
		d.anHourLater()
		d.poll()
	}
	assert.False(t, d.ended(), "the daemon answers for 5 hours, its terminal runs")
	assert.Len(t, d.hub.events, 6, "told again, so the hub keeps it live")
	assert.Equal(t, codexAway, d.hub.problems[5])
	assert.Empty(t, d.hub.asked, "no message is leased for it")

	d.list("t1")
	d.poll()
	assert.Empty(t, d.hub.problems[6], "takes messages again")
	assert.Equal(t, []string{"codex-t1"}, d.hub.asked)
	assert.False(t, d.ended())
}

// The daemon that listed the thread lets go of it: closed, at once.
func TestCodex_LetGoByTheDaemonEnds(t *testing.T) {
	d := newCodexDesk(t)
	d.list()
	d.anHourLater() // no poll for a while: the runner or the machine slept
	d.poll()
	assert.False(t, d.ended(), "one answer: the daemon may be stopping")
	d.anHourLater()
	d.poll()
	assert.True(t, d.ended(), "it goes on without the thread, whatever terminals run")
}

// The daemon holds the thread but leaves it out of the metadata.
func TestCodex_LoadedWithoutMetadataStaysOpen(t *testing.T) {
	d := newCodexDesk(t)
	d.fc.mu.Lock()
	d.fc.threads["t1"] = "active"
	d.fc.mu.Unlock()
	d.poll()
	d.fc.mu.Lock()
	d.fc.unlisted = true
	d.fc.mu.Unlock()
	d.terminals = nil
	for range 2 {
		d.anHourLater()
		d.poll()
	}
	assert.Equal(t, []string{"codex-t1 Stop", "codex-t1 UserPromptSubmit", "codex-t1 Stop", "codex-t1 Stop"}, d.hub.events, "open, and not working for ever")
	assert.Empty(t, d.hub.problems[3])
	assert.NotEmpty(t, d.hub.asked, "its messages are leased")
}

// A thread that was away before the restart keeps its time: a terminal opened
// since does not hold it.
func TestCodex_RestartKeepsSinceWhenAThreadIsAway(t *testing.T) {
	d := newCodexDesk(t)
	d.restartDaemon()
	d.anHourLater()
	d.poll()
	require.False(t, d.ended())
	d.terminals = []time.Duration{10 * time.Minute}
	d.runner()
	d.poll()
	assert.True(t, d.ended())
}

// A thread outside the served folders is not told to the hub, by no runner.
func TestCodex_RestartTellsNothingOfOtherFolders(t *testing.T) {
	d := newCodexDesk(t)
	d.list("t1", "private")
	for range 2 {
		d.r.Codex.Cwds = []string{"/w/t1"}
		d.poll()
		d.runner()
	}
	for _, e := range d.hub.events {
		assert.NotContains(t, e, "private")
	}
	assert.NotContains(t, d.r.state.Codex, "codex-private")
}

func TestCodex_MissingThreadEndsWithItsTerminal(t *testing.T) {
	for name, tc := range map[string]struct {
		terminals []time.Duration
		psErr     error
		silent    bool // the daemon is gone too
		end       bool
	}{
		"its terminal runs":            {terminals: []time.Duration{100 * time.Hour}},
		"no terminal runs":             {end: true},
		"only a newer terminal runs":   {terminals: []time.Duration{time.Minute}, end: true},
		"terminals not known":          {psErr: errors.New("no ps")},
		"no daemon, its terminal runs": {terminals: []time.Duration{100 * time.Hour}, silent: true},
		"no daemon and no terminal":    {silent: true, end: true},
	} {
		t.Run(name, func(t *testing.T) {
			d := newCodexDesk(t)
			d.terminals, d.psErr = tc.terminals, tc.psErr
			d.restartDaemon()
			if tc.silent {
				d.r.Codex.Sock += ".gone"
			}
			d.poll()
			assert.False(t, d.ended(), "not before the terminals were looked at")
			d.anHourLater()
			d.poll()
			assert.Equal(t, tc.end, d.ended())
		})
	}
}

// The first list a new runner gets is no more complete than any other: the
// daemon may have restarted together with the runner.
func TestCodex_FirstListOfANewRunnerEndsNothing(t *testing.T) {
	d := newCodexDesk(t)
	d.restartDaemon()
	d.runner()
	d.poll()
	d.anHourLater()
	d.poll()
	assert.False(t, d.ended())
	assert.Equal(t, codexAway, d.hub.problems[len(d.hub.problems)-1], "still told, by the new runner")

	d.terminals = nil // and now the person closes it
	d.runner()
	d.poll()
	d.anHourLater()
	d.poll()
	assert.True(t, d.ended(), "the end is told although this runner never saw the thread")
}
