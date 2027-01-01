package sessionrelay

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/hubtime"
)

// endsOfHub is what the fake hub knows of time and of ends. Each answer comes a
// second after the one before, on a clock that is not the one of this machine.
type endsOfHub struct {
	time                time.Time
	oldClock            bool     // it does not tell its time
	closedAt, checkedAt []string // of the SessionEnds it took
	dropEnds            int      // so many ends are answered as dropped
	versionDown         bool     // /version answers 503
}

func (h *fakeHub) tellTime(w http.ResponseWriter, r *http.Request) {
	if h.versionDown && r.URL.Path == "/version" {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if h.time.IsZero() {
		h.time = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	h.time = h.time.Add(time.Second)
	if !h.oldClock {
		w.Header().Set(hubtime.Header, stamp(h.time))
	}
}

func stamp(at time.Time) string { return at.Format(time.RFC3339Nano) }

// note records an event as the hub took it.
func (h *fakeHub) note(sid, event string, in map[string]json.RawMessage) {
	h.events = append(h.events, sid+" "+event)
	if event == "SessionEnd" {
		var at, checked string
		_ = json.Unmarshal(in["closed_at"], &at)
		_ = json.Unmarshal(in["checked_at"], &checked)
		h.closedAt, h.checkedAt = append(h.closedAt, at), append(h.checkedAt, checked)
	}
}

func (h *fakeHub) answerEvent(w http.ResponseWriter, event string) {
	dropped := event == "SessionEnd" && h.dropEnds > 0
	if dropped {
		h.dropEnds--
	}
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]bool{"stored": !dropped})
}

func TestHubNow(t *testing.T) {
	h := &Hub{}
	hear := func(at string) { h.heard(&http.Response{Header: http.Header{hubtime.Header: {at}}}) }
	hear("")
	assert.True(t, h.Now().IsZero(), "an older hub")
	hear("2026-12-15T12:00:01.5Z")
	hear("2026-12-15T12:00:00Z")
	hear("soon")
	assert.Equal(t, "2026-12-15T12:00:01.5Z", stamp(h.Now()), "an answer that was overtaken changes nothing")
}

// closes takes t1 off the daemon's list until it counts as closed.
func (d *codexDesk) closes() {
	d.t.Helper()
	d.list()
	d.poll()
	d.anHourLater()
	d.poll()
}

// The thread closes after a look that found it. A terminal that the daemon does
// not list may take it up and claim before the next look: only what is older than
// that look is the closed one's, whatever the list of processes says.
func TestCodex_TakenUpBetweenLooks(t *testing.T) {
	for name, change := range map[string]func(d *codexDesk){
		"its terminal runs":     func(*codexDesk) {},
		"no terminal is seen":   func(d *codexDesk) { d.terminals = nil },
		"nobody knows":          func(d *codexDesk) { d.psErr = assert.AnError },
		"the runner restarts":   func(d *codexDesk) { d.terminals = nil; d.list(); d.poll(); d.runner() },
		"the hub refuses a bit": func(d *codexDesk) { d.terminals = nil; d.hub.refuseEnd = http.StatusServiceUnavailable },
	} {
		t.Run(name, func(t *testing.T) {
			d := newCodexDesk(t)
			before := stamp(d.hub.time)
			d.poll() // found; from here on a claim can be of another life
			change(d)
			d.closes()
			d.poll()
			d.hub.refuseEnd = 0
			d.poll()
			assert.Equal(t, []string{before}, d.hub.closedAt)
		})
	}
}

// Closed, and perhaps taken up again, while no runner ran: the last look counts
// that the runner before wrote down.
func TestCodex_ClosedWhileNoRunnerRan(t *testing.T) {
	d := newCodexDesk(t)
	d.hub.time = d.hub.time.Add(2 * time.Minute) // written down once a minute
	d.poll()
	before := stamp(d.hub.time)
	d.poll()
	d.poll()
	d.list()
	d.runner()
	d.terminals = []time.Duration{time.Minute}
	d.poll()
	d.anHourLater()
	d.poll()
	d.poll()
	assert.Equal(t, []string{before}, d.hub.closedAt)
}

// The hub does not take the end for a while, also over a restart of the runner.
// The clock of the machine has no part in it: the times are the hub's own.
func TestCodex_TheProofKeepsItsTime(t *testing.T) {
	d := newCodexDesk(t)
	before := stamp(d.hub.time)
	d.poll()
	d.hub.refuseEnd = http.StatusServiceUnavailable
	d.closes()
	d.poll()
	d.runner()
	d.poll()
	d.hub.refuseEnd = 0
	d.poll()
	assert.Equal(t, []string{before}, d.hub.closedAt)
	assert.Greater(t, d.hub.checkedAt[0], before)
	assert.Empty(t, d.r.Codex.open.proved)
}

// The hub does not tell its time at the first look of a new runner. What the runner
// before wrote down holds: of an open thread, and of an end not taken yet.
func TestCodex_FirstLookWithoutATime(t *testing.T) {
	for name, ended := range map[string]bool{"the thread is open": false, "its end is not taken yet": true} {
		t.Run(name, func(t *testing.T) {
			d := newCodexDesk(t)
			d.hub.time = d.hub.time.Add(2 * time.Minute) // written down once a minute
			d.poll()
			before := stamp(d.hub.time)
			d.poll()
			if ended {
				d.hub.refuseEnd = http.StatusServiceUnavailable
				d.closes()
				d.hub.refuseEnd = 0
			}
			d.runner()
			d.hub.versionDown = true
			d.poll()
			assert.Empty(t, d.hub.closedAt)
			if !ended {
				assert.Equal(t, before, stamp(d.r.Codex.open.known["codex-t1"].heldAt))
				return
			}
			d.hub.versionDown = false
			d.poll()
			assert.Equal(t, []string{before}, d.hub.closedAt)
		})
	}
}

// The same look finds the thread open again. That disproves the end, but what was
// claimed before is still its own, and goes when it closes the next time.
func TestCodex_OpenAgainAtALookWithoutATime(t *testing.T) {
	d := newCodexDesk(t)
	d.hub.time = d.hub.time.Add(2 * time.Minute)
	d.poll()
	before := stamp(d.hub.time)
	d.poll()
	d.hub.refuseEnd = http.StatusServiceUnavailable
	d.closes()
	d.hub.refuseEnd = 0

	d.runner()
	d.hub.versionDown = true
	d.list("t1")
	d.poll()
	assert.Empty(t, d.hub.closedAt, "it is open")
	d.hub.versionDown = false
	d.closes()
	assert.Equal(t, []string{before}, d.hub.closedAt)
}

// The person takes the thread off the hub, but its terminal is open. The hub is
// down meanwhile, so the next runner tells the end.
func TestCodex_TurnedOffIsNoProof(t *testing.T) {
	for name, change := range map[string]func(r *Relay){
		"the channel": func(r *Relay) { r.Codex.Flag += ".off" },
		"the folder":  func(r *Relay) { r.Codex.Cwds = []string{"/other"} },
	} {
		t.Run(name, func(t *testing.T) {
			d := newCodexDesk(t)
			d.hub.refuseEnd = http.StatusServiceUnavailable
			change(d.r)
			d.poll()
			d.runner()
			change(d.r)
			d.hub.refuseEnd = 0
			d.poll()
			assert.Equal(t, []string{""}, d.hub.closedAt)
		})
	}
}

// Turned off while the hub was down and on again, with the daemon new and the
// terminal not back yet.
func TestCodex_TurnedOnAgainIsNoProof(t *testing.T) {
	d := newCodexDesk(t)
	d.hub.refuseEnd = http.StatusServiceUnavailable
	flag := d.r.Codex.Flag
	d.r.Codex.Flag += ".off"
	d.poll()
	d.r.Codex.Flag = flag
	d.restartDaemon()
	d.hub.refuseEnd = 0
	d.poll()
	assert.Equal(t, []string{""}, d.hub.closedAt)
}

// The proof is void once the channel was off, also for the next runner.
func TestCodex_TurnedOffDropsTheProof(t *testing.T) {
	d := refusedEnd(t, http.StatusServiceUnavailable)
	d.r.Codex.Flag += ".off"
	d.poll()
	d.runner()
	d.hub.refuseEnd = 0
	d.poll()
	assert.Equal(t, []string{""}, d.hub.closedAt)
}

func TestCodex_AnOlderHubGetsNoTime(t *testing.T) {
	d := newCodexDesk(t)
	d.hub.oldClock = true
	d.r.Hub.now, d.r.Codex.open.known["codex-t1"].heldAt = time.Time{}, time.Time{}
	d.list()
	d.poll()
	d.anHourLater()
	d.poll()
	assert.Equal(t, []string{""}, d.hub.closedAt)
}
