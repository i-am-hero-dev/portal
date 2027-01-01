package model_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/epicqa/model"
)

// The end of a later round records the open findings that it says are still open: not the
// closed ones, and never an idea or noise, which are not carried at all.
func TestEnd_Filings(t *testing.T) {
	open := []model.Finding{
		{Key: "DEMO-1/defect/S1/a", Kind: model.KindDefect, Evidence: "old"},
		{Key: "DEMO-1/defect/S1/b", Kind: model.KindDefect},
		{Key: "DEMO-1/gap/S1/c", Kind: model.KindGap},
	}
	r := &model.Round{Open: open, After: 1, SHA: "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"}
	rechecks := []model.Recheck{
		{Key: open[0].Key, State: model.RecheckOpen, Evidence: "new"},
		{Key: open[1].Key, State: model.RecheckClosed, Evidence: "gone"},
		{Key: open[2].Key, State: model.RecheckOpen, Evidence: "new"},
	}
	end, err := r.Accept(&model.Result{Commit: r.SHA, Rechecks: rechecks})
	require.NoError(t, err)
	assert.Equal(t, []model.Filing{
		{Key: open[0].Key, Kind: model.KindDefect, State: model.FilingPending, Carried: true},
		{Key: open[2].Key, Kind: model.KindGap, State: model.FilingPending, Carried: true},
	}, end.Filings())

	r.Rechecks = rechecks
	assert.Equal(t, "new", r.Finding(open[0].Key).Evidence, "what this round saw")
	assert.Equal(t, "old", r.Open[0].Evidence, "the history stays")
	assert.Nil(t, r.Finding("DEMO-1/beyond/S1/idea"))
}

// An idea expires with its round and noise never comes back: neither is open for the next.
func TestRound_IdeasAndNoiseAreNotStillOpen(t *testing.T) {
	r := &model.Round{Findings: []model.Finding{{Key: "DEMO-1/beyond/S1/a", Kind: model.KindBeyond}, {Key: "DEMO-1/noise/S1/b", Kind: model.KindNoise}}}
	assert.Empty(t, r.StillOpen())
}
