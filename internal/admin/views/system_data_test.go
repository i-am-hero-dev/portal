package views

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/admin/model"
)

var sysNow = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

// The waiter's three answers read differently in words and in tone: up is
// plain, down is red, unknown (Temporal silent) is amber and never "down".
func TestWaiterStat_UpDownUnknown(t *testing.T) {
	recent, old := sysNow.Add(-20*time.Second), sysNow.Add(-10*time.Minute)
	for name, tc := range map[string]struct {
		w           model.Waiter
		value, tone string
		note        string
	}{
		"up":           {model.Waiter{Known: true, LastPollAt: &recent}, "up", "", "polled 20s ago"},
		"down, stale":  {model.Waiter{Known: true, LastPollAt: &old}, "down", "red", "last poll 10 min ago"},
		"down, nobody": {model.Waiter{Known: true}, "down", "red", "nothing polls the queue"},
		"unknown":      {model.Waiter{}, "unknown", "amber", "Temporal did not answer"},
	} {
		got := waiterStat(tc.w, sysNow)
		assert.Equal(t, tc.value, got.Value, name)
		assert.Equal(t, tc.tone, got.Tone, name)
		assert.Equal(t, tc.note, got.Note, name)
	}
}

// A failure count is plain at zero, red above it, and amber "unknown" when
// Temporal could not be asked (not a false zero).
func TestFailureCounts_Tone(t *testing.T) {
	assert.Empty(t, workflowsStat(model.Errors{WorkflowsKnown: true}).Tone)
	assert.Equal(t, "red", workflowsStat(model.Errors{WorkflowsKnown: true, FailedWorkflows: 2}).Tone)
	u := workflowsStat(model.Errors{})
	assert.Equal(t, "unknown", u.Value)
	assert.Equal(t, "amber", u.Tone)
	assert.Equal(t, "red", countStat("failed runs 24h", 1, true, "agent runs").Tone)
}

// The rendered panel draws a down waiter as a red chip, keeps the word, and
// stamps the time the numbers were read.
func TestSystemPanel_DownIsAChip(t *testing.T) {
	var b bytes.Buffer
	s := &model.System{Now: sysNow, Waiter: model.Waiter{Known: true}, Runners: model.RunnerCounts{Paired: 2, Online: 1}}
	require.NoError(t, systemPanel(s).Render(context.Background(), &b))
	html := b.String()
	assert.Contains(t, html, `t-chip t-s-red`)
	assert.Contains(t, html, ">down<")
	assert.Contains(t, html, "as of 12:00:00 UTC")
	assert.Contains(t, html, "1 / 2")
}

// The top-source tile names the biggest group, cuts a long name, and says
// "none" for an empty list.
func TestTopStat(t *testing.T) {
	assert.Equal(t, stat{"top source", "x", "5 sign-ups"}, topStat("top source", []model.Count{{Label: "x", N: 5}, {Label: "y", N: 1}}))
	long := topStat("top source", []model.Count{{Label: "a-very-long-referrer-host.example.com", N: 2}})
	assert.Equal(t, "a-very-long-referrer-…", long.Value)
	assert.Equal(t, "none", topStat("top country", nil).Value)
}

// The workers tile agrees with the waiter tile: a stale poller listing does
// not show a worker under a "down" waiter.
func TestPollersText(t *testing.T) {
	recent, old := sysNow.Add(-5*time.Second), sysNow.Add(-5*time.Minute)
	assert.Equal(t, "2", pollersText(model.Waiter{Known: true, Pollers: 2, LastPollAt: &recent}, sysNow))
	assert.Equal(t, "0", pollersText(model.Waiter{Known: true, Pollers: 1, LastPollAt: &old}, sysNow))
	assert.Equal(t, "unknown", pollersText(model.Waiter{}, sysNow))
}

func TestSystemPanel_StaleTemporalSampleIsLabelled(t *testing.T) {
	var b bytes.Buffer
	s := &model.System{Now: sysNow, TemporalSampleAt: sysNow.Add(-3 * time.Minute), TemporalStale: true}
	require.NoError(t, systemPanel(s).Render(context.Background(), &b))
	assert.Contains(t, b.String(), "Temporal sampled 3 min ago")
	assert.Equal(t, 4, strings.Count(b.String(), ">stale<"))
}
