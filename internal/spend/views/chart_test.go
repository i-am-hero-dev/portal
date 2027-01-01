package views

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/spend/model"
)

func TestHourName_WhenTheClocksChange(t *testing.T) {
	kyiv, err := time.LoadLocation("Europe/Kyiv")
	require.NoError(t, err)
	var autumn, spring [4]string
	for h := range 4 {
		autumn[h] = hourName(time.Date(2026, 10, 24, 23+h, 0, 0, 0, time.UTC).In(kyiv))
		spring[h] = hourName(time.Date(2026, 3, 28, 23+h, 0, 0, 0, time.UTC).In(kyiv))
	}
	assert.Equal(t, [4]string{"02:00–03:00", "03:00–04:00 EEST", "03:00–04:00 EET", "04:00–05:00"}, autumn)
	assert.Equal(t, [4]string{"01:00–02:00", "02:00–03:00", "04:00–05:00", "05:00–06:00"}, spring)
}

// A bar with many tasks lists eight; the others are one line that opens.
func TestChart_ManyTasks(t *testing.T) {
	now := time.Date(2026, 12, 23, 21, 40, 0, 0, time.UTC)
	render := func(n int) string {
		c := model.NewChart(model.ViewDays, now, now)
		c.Fill([]model.TaskBar{{At: c.Bars[29].At, USD: float64(n)}})
		tasks := make([]ChartTask, n)
		for i := range tasks {
			tasks[i] = ChartTask{Key: fmt.Sprintf("DEMO-%d", i+1), Title: "Demo", USD: 1}
		}
		var b bytes.Buffer
		require.NoError(t, Chart(NewChartView("p", c, 29, false, tasks)).Render(context.Background(), &b))
		return b.String()
	}
	assert.NotContains(t, render(9), "<details", "one more row takes the place of the line")
	many := render(12)
	assert.Contains(t, many, "4 more · $4.00")
	assert.Contains(t, many, "/t/DEMO-12")
}

// The date stands under the first hour of a day, also where that is 01:00.
func TestChartView_TickOfADayWithoutMidnight(t *testing.T) {
	loc, err := time.LoadLocation("America/Santiago")
	require.NoError(t, err)
	now := time.Date(2026, 9, 6, 15, 0, 0, 0, time.UTC).In(loc)
	v := NewChartView("p", model.NewChart(model.ViewHours, now, now), 0, false, nil)
	var dates []string
	for i := range v.Chart.Bars {
		if full, _, strong := v.tick(&v.Chart.Bars[i]); strong {
			dates = append(dates, full)
		}
	}
	assert.Equal(t, []string{"Sat 5 Sep", "Sun 6 Sep"}, dates)
}
