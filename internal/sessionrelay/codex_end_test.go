package sessionrelay

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// refusedEnd closes t1 while the hub answers its SessionEnd with status.
func refusedEnd(t *testing.T, status int) *codexDesk {
	t.Helper()
	d := newCodexDesk(t)
	d.hub.refuseEnd = status
	d.list()
	d.poll()
	d.anHourLater()
	d.poll()
	require.Equal(t, 1, d.hub.refused)
	require.False(t, d.ended())
	return d
}

func (d *codexDesk) ends() (n int) {
	for _, e := range d.hub.events {
		if e == "codex-t1 SessionEnd" {
			n++
		}
	}
	return n
}

// The hub fails on the end of a session, and the runner restarts: the next one
// tells it, once.
func TestCodex_EndOutlivesHubErrorAndRestart(t *testing.T) {
	for name, restarts := range map[string]int{"no restart": 0, "one restart": 1, "the hub is down over a restart": 2} {
		t.Run(name, func(t *testing.T) {
			d := refusedEnd(t, http.StatusServiceUnavailable)
			for i := range restarts {
				if i > 0 {
					d.poll() // still refused
				}
				d.runner()
			}
			d.hub.refuseEnd = 0
			d.poll()
			assert.Equal(t, 1, d.ends())
			d.poll()
			d.runner()
			d.poll()
			assert.Equal(t, 1, d.ends(), "taken: not told again")
		})
	}
}

// The channel is turned off while the hub is down.
func TestCodex_EndOfTheChannelOutlivesARestart(t *testing.T) {
	d := newCodexDesk(t)
	d.hub.refuseEnd = http.StatusServiceUnavailable
	d.r.Codex.Flag += ".off"
	d.poll()
	d.runner()
	d.r.Codex.Flag += ".off"
	d.hub.refuseEnd = 0
	d.poll()
	assert.Equal(t, 1, d.ends())
}

// The thread is opened again before its end was told: it is open.
func TestCodex_ThreadBackCancelsItsEnd(t *testing.T) {
	d := refusedEnd(t, http.StatusServiceUnavailable)
	d.runner()
	d.list("t1")
	d.hub.refuseEnd = 0
	d.poll()
	d.runner()
	d.poll()
	assert.Zero(t, d.ends())
	assert.Equal(t, []string{"codex-t1"}, d.hub.asked)
}

// A refusal that will not change is not asked for ever.
func TestCodex_EndRefusedForGoodIsDropped(t *testing.T) {
	for status, tries := range map[int]int{
		http.StatusUnprocessableEntity: 1, http.StatusConflict: 1,
		http.StatusForbidden: 3, http.StatusNotFound: 3, http.StatusTooManyRequests: 3, // perhaps a proxy, or for now
	} {
		d := refusedEnd(t, status)
		d.poll()
		d.runner()
		d.poll()
		assert.Equal(t, tries, d.hub.refused, status)
	}
}

// The runner may stop while the end is on its way: it is on the disk by then.
func TestCodex_EndIsWrittenBeforeItIsTold(t *testing.T) {
	d := newCodexDesk(t)
	var onDisk relayState
	d.hub.onEnd = func() {
		b, err := os.ReadFile(d.state)
		if err == nil {
			err = json.Unmarshal(b, &onDisk)
		}
		assert.NoError(t, err)
	}
	d.list()
	d.poll()
	d.anHourLater()
	d.poll()
	require.Equal(t, 1, d.ends())
	assert.True(t, onDisk.Codex["codex-t1"].Ended)
}

// The thread is opened again while its end still waits, and the daemon holds it
// before it has its metadata: it is open, with what was known of it.
func TestCodex_LoadedAgainCancelsItsEnd(t *testing.T) {
	for name, restart := range map[string]bool{"same runner": false, "after a restart": true} {
		t.Run(name, func(t *testing.T) {
			d := refusedEnd(t, http.StatusServiceUnavailable)
			if restart {
				d.runner()
			}
			d.list("t1")
			d.unlisted(true)
			d.hub.refuseEnd = 0
			told := len(d.hub.events)
			d.poll()
			assert.Equal(t, []string{"codex-t1 Stop"}, d.hub.events[told:], "told at once: the hub may have taken the end and lost its answer")
			assert.Equal(t, "/w/t1", d.r.Codex.open.known["codex-t1"].Cwd)
			assert.Equal(t, []string{"codex-t1"}, d.hub.asked)
			d.unlisted(false)
			d.poll()
			d.runner()
			d.poll()
			assert.Zero(t, d.ends())

			d.list() // and closed for good
			d.poll()
			d.anHourLater()
			d.poll()
			assert.Equal(t, 1, d.ends())
		})
	}
}

// While the daemon is silent nobody knows whether a running terminal has opened
// the thread again, so an end waits. With no terminal there is nobody.
func TestCodex_EndWaitsForASilentDaemon(t *testing.T) {
	d := refusedEnd(t, http.StatusServiceUnavailable)
	d.runner()
	d.hub.refuseEnd = 0
	d.r.Codex.Sock += ".gone"
	d.terminals = []time.Duration{time.Minute}
	d.poll()
	assert.Zero(t, d.ends(), "a terminal runs")
	d.psErr = errors.New("no ps")
	d.poll()
	assert.Zero(t, d.ends(), "terminals not known")
	d.psErr, d.terminals = nil, nil
	d.poll()
	assert.Equal(t, 1, d.ends())
}

func (d *codexDesk) unlisted(on bool) {
	d.fc.mu.Lock()
	defer d.fc.mu.Unlock()
	d.fc.unlisted = on
}
