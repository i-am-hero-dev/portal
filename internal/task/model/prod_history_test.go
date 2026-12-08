package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

func TestWithHistory_FirstRunStartsHistory(t *testing.T) {
	at := utc.Now()
	got := WithHistory(nil, ProdCheck{Pass: true, Status: 200, At: at})
	require.Len(t, got.History, 1)
	assert.Equal(t, ProdRun{Pass: true, Status: 200, At: at}, got.History[0])
}

func TestWithHistory_KeepsNewestRuns(t *testing.T) {
	prev := &ProdCheck{}
	base := utc.Now()
	for i := 0; i < HistoryRuns; i++ {
		prev.History = append(prev.History, ProdRun{Status: 500, At: base.Add(time.Duration(i) * time.Minute)})
	}
	got := WithHistory(prev, ProdCheck{Pass: true, Status: 200, At: base.Add(time.Hour)})
	require.Len(t, got.History, HistoryRuns)
	assert.Equal(t, 200, got.History[HistoryRuns-1].Status, "newest last")
	assert.Equal(t, base.Add(time.Minute), got.History[0].At, "oldest dropped")
	assert.Len(t, prev.History, HistoryRuns, "previous check untouched")
}
