package views

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func TestResponseMeta(t *testing.T) {
	assert.Equal(t, "1.5 KB · 84 ms · application/json",
		responseMeta(&model.ProdCheck{Bytes: 1536, DurationMs: 84, ContentType: "application/json; charset=utf-8"}))
	assert.Empty(t, responseMeta(&model.ProdCheck{}), "old checks show nothing")
}

func TestCheckRuns_PadsToTheLeftNewestLast(t *testing.T) {
	at := utc.Now()
	c := &model.ProdCheck{History: []model.ProdRun{{Pass: false, Status: 503, At: at}, {Pass: true, Status: 200, At: at.Add(time.Minute)}}}
	runs := checkRuns(c)
	require.Len(t, runs, model.HistoryRuns)
	assert.Empty(t, runs[0].Class, "empty slot")
	assert.Equal(t, "bad", runs[model.HistoryRuns-2].Class)
	assert.Equal(t, "on", runs[model.HistoryRuns-1].Class)
	assert.Contains(t, runs[model.HistoryRuns-1].Title, "pass · 200")
	assert.Nil(t, checkRuns(&model.ProdCheck{}))
}
