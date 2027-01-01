package views

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/spend/model"
)

func renderEstimate(t *testing.T, list ...model.Estimate) string {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, EstimateRow(&EstimateView{TaskID: "abc", Version: "v2", Estimates: list}).Render(context.Background(), &b))
	return b.String()
}

func TestEstimateRow_NumbersAndTheirTasks(t *testing.T) {
	at := time.Date(2026, 12, 20, 10, 5, 0, 0, time.UTC)
	out := renderEstimate(t, model.Estimate{Tier: "1", Known: 7, MedianUSD: 4, P25USD: 2.5, P75USD: 7, LeftOut: 2, CountedAt: at, Tasks: []model.EstimateTask{
		{Key: "DEMO-7", Title: `<script>alert(1)</script>`, USD: 5, DoneAt: at, Version: "v2"},
		{Key: `DEMO"><img src=x>`, USD: 0, DoneAt: at, Version: "v1"},
	}})
	assert.Contains(t, out, "$4.00")
	assert.Contains(t, out, "half cost $2.50–$7.00")
	assert.Contains(t, out, "7 done tasks of tier 1")
	assert.Contains(t, out, "2 left out")
	assert.Contains(t, out, `href="/t/DEMO-7"`)
	assert.Contains(t, out, "and 5 finished before these")
	assert.Contains(t, out, "last at 2026-12-20 10:05 UTC")
	assert.Contains(t, out, "1 of the tasks listed here has a tier from another version")
	assert.NotContains(t, out, "<script>")
	assert.NotContains(t, out, "<img")
	assert.NotContains(t, out, " hidden")
}

func TestEstimateRow_NotEnoughAndNothing(t *testing.T) {
	out := renderEstimate(t, model.Estimate{Tier: "2", Known: 4, MedianUSD: 3, LeftOut: 2})
	assert.Contains(t, out, "not enough data")
	assert.Contains(t, out, "tier 2: 4 of 5 done tasks with a known spend")
	assert.Contains(t, out, "2 left out")
	assert.NotContains(t, out, "$3.00")
	assert.Contains(t, renderEstimate(t), " hidden", "no tier: the root stays, hidden")
}
