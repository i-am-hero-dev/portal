package model_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/spend/model"
)

func TestNewChart_BarsOfAView(t *testing.T) {
	kyiv, err := time.LoadLocation("Europe/Kyiv")
	require.NoError(t, err)
	now := time.Date(2026, 12, 23, 21, 40, 0, 0, kyiv)

	days := model.NewChart(model.ViewDays, now, now)
	require.Len(t, days.Bars, 30)
	assert.Equal(t, time.Date(2026, 11, 24, 0, 0, 0, 0, kyiv), days.From())
	assert.Equal(t, time.Date(2026, 12, 24, 0, 0, 0, 0, kyiv), days.To())
	assert.Equal(t, "day", days.Unit())

	hours := model.NewChart(model.ViewHours, now, now)
	require.Len(t, hours.Bars, 48)
	assert.Equal(t, time.Date(2026, 12, 23, 21, 0, 0, 0, kyiv).Unix(), hours.Bars[47].At.Unix())

	today := model.NewChart(model.ViewDay, now, now)
	require.Len(t, today.Bars, 24)
	assert.False(t, today.Bars[21].Later)
	assert.True(t, today.Bars[22].Later)

	// The clocks go back: this day has 25 hours.
	long := time.Date(2026, 10, 25, 0, 0, 0, 0, kyiv)
	assert.Len(t, model.NewChart(model.ViewDay, long, long.AddDate(0, 0, 3)).Bars, 25)

	assert.True(t, model.ShownDay(days.From(), now))
	assert.False(t, model.ShownDay(days.From().Add(-time.Hour), now))
	assert.False(t, model.ShownDay(now.AddDate(0, 0, 1), now))
}

func TestChart_FillAndChoose(t *testing.T) {
	now := time.Date(2026, 12, 23, 21, 40, 0, 0, time.UTC)
	c := model.NewChart(model.ViewDays, now, now)
	assert.Equal(t, 29, c.Choose(0), "nothing spent: today")
	a, b := bson.NewObjectID(), bson.NewObjectID()
	c.Fill([]model.TaskBar{
		{At: c.Bars[3].At, TaskID: a, USD: 1},
		{At: c.Bars[3].At, TaskID: b, USD: 2, UnpricedTokens: 5},
		{At: c.Bars[5].At, TaskID: a, UnpricedTokens: 7},
		{At: c.From().Add(-time.Hour), TaskID: a, USD: 100},
	})
	assert.InDelta(t, 3, c.USD, 1e-9)
	assert.EqualValues(t, 12, c.Tokens)
	assert.Equal(t, 3, c.Peak)
	assert.Equal(t, b, c.Bars[3].Tasks[0].TaskID, "the dearest first")
	assert.Equal(t, 5, c.Choose(0), "the newest with work")
	assert.Equal(t, 3, c.Choose(c.Bars[3].At.Unix()))
	assert.Equal(t, 5, c.Choose(1), "a bar that is gone")
	assert.Equal(t, 2, c.Busy())
}

func TestChart_Scale(t *testing.T) {
	now := time.Date(2026, 12, 23, 21, 40, 0, 0, time.UTC)
	for _, x := range []struct{ peak, step, top float64 }{
		{0, 1, 1}, {47.38, 20, 60}, {12.91, 5, 15}, {5.03, 2, 6}, {4, 1, 4}, {0.03, 0.01, 0.03}, {900, 500, 1000}, {41, 20, 60},
	} {
		c := model.NewChart(model.ViewDays, now, now)
		c.Fill([]model.TaskBar{{At: c.From(), USD: x.peak}})
		step, top := c.Scale()
		assert.InDelta(t, x.step, step, 1e-9, x.peak)
		assert.InDelta(t, x.top, top, 1e-9, x.peak)
	}
}

// In the night the clocks go back 03:xx comes twice; the last bar is the hour that runs.
func TestNewChart_TheHourThatComesTwice(t *testing.T) {
	kyiv, err := time.LoadLocation("Europe/Kyiv")
	require.NoError(t, err)
	for _, hour := range []int{0, 1} { // 03:20 summer time, 03:20 winter time
		now := time.Date(2026, 10, 25, hour, 20, 5, 0, time.UTC).In(kyiv)
		c := model.NewChart(model.ViewHours, now, now)
		assert.Equal(t, time.Date(2026, 10, 25, hour, 0, 0, 0, time.UTC), c.Bars[47].At.UTC())
		assert.False(t, c.Bars[47].Later)
	}
}

// Where the clocks change at midnight a day begins at 01:00, or has 00:00 twice.
func TestNewChart_ClocksChangeAtMidnight(t *testing.T) {
	for _, x := range []struct {
		zone       string
		day        time.Time
		start, end string
		hours      int
	}{
		{"America/Santiago", time.Date(2026, 9, 6, 0, 0, 0, 0, time.UTC), "2026-09-06T01:00:00-03:00", "2026-09-07T00:00:00-03:00", 23},
		{"America/Santiago", time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC), "2026-09-05T00:00:00-04:00", "2026-09-06T01:00:00-03:00", 24},
		{"America/Santiago", time.Date(2026, 4, 4, 0, 0, 0, 0, time.UTC), "2026-04-04T00:00:00-03:00", "2026-04-05T00:00:00-04:00", 25},
		{"America/Havana", time.Date(2019, 11, 3, 0, 0, 0, 0, time.UTC), "2019-11-03T00:00:00-04:00", "2019-11-04T00:00:00-05:00", 25},
	} {
		loc, err := time.LoadLocation(x.zone)
		require.NoError(t, err)
		now := x.day.AddDate(0, 0, 1).Add(16 * time.Hour).In(loc)
		c := model.NewChart(model.ViewDay, x.day, now)
		assert.Equal(t, x.start, c.From().Format(time.RFC3339), x.zone)
		assert.Equal(t, x.end, c.To().Format(time.RFC3339), x.zone)
		assert.Len(t, c.Bars, x.hours, x.zone)

		days := model.NewChart(model.ViewDays, now, now)
		for i := range days.Bars {
			b := &days.Bars[i]
			assert.Equal(t, x.day.AddDate(0, 0, i-28).Format(time.DateOnly), b.At.Format(time.DateOnly), "a bar for each date")
			if i > 0 {
				assert.Equal(t, days.Bars[i-1].End, b.At, "no gap and no overlap")
			}
		}
		assert.Equal(t, x.start, days.Bars[28].At.Format(time.RFC3339), "the same start in both views")
	}
}
