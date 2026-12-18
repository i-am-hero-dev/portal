package model_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/admin/model"
	authmodel "iamhero.dev/internal/auth/model"
)

var now = time.Date(2026, 12, 18, 15, 30, 0, 0, time.UTC)

// Every one of the 30 days is present, today is the last, and a sign-up on
// the first and on the last instant of the window is counted once, in its day.
func TestBuildSignupStats_DaysAndWindowEdges(t *testing.T) {
	first := time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC) // 30 days ending 2026-12-18
	rows := []model.SignupRow{
		{CreatedAt: first},
		{CreatedAt: first.Add(-time.Nanosecond)}, // the day before: out
		{CreatedAt: now},
		{CreatedAt: time.Date(2026, 12, 18, 23, 59, 59, 0, time.UTC)},
		{CreatedAt: time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)}, // tomorrow: out
	}
	s := model.BuildSignupStats(rows, now)
	require.Len(t, s.Days, model.SignupDays)
	assert.Equal(t, first, s.Since)
	assert.Equal(t, int64(3), s.Total)
	assert.Equal(t, int64(1), s.Days[0].N)
	assert.Equal(t, int64(2), s.Days[29].N)
	assert.Equal(t, time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC), s.Days[29].Day)
	assert.Equal(t, int64(3), s.NoRecord)
}

// Source is utm_source, else the referrer host, else direct; country is
// upper-cased; no record is its own group; case does not split a group.
func TestBuildSignupStats_Groups(t *testing.T) {
	rows := []model.SignupRow{
		{CreatedAt: now, Signup: &authmodel.Signup{Country: "ua", UTMSource: "X"}},
		{CreatedAt: now, Signup: &authmodel.Signup{Country: "UA", UTMSource: "x", Referrer: "https://ignored.example.com"}},
		{CreatedAt: now, Signup: &authmodel.Signup{Referrer: "https://News.Example.com/p"}},
		{CreatedAt: now, Signup: &authmodel.Signup{}},
		{CreatedAt: now},
	}
	s := model.BuildSignupStats(rows, now)
	assert.Equal(t, []model.Count{{"x", 2}, {"direct", 1}, {"news.example.com", 1}, {"no record", 1}}, s.BySource)
	assert.Equal(t, []model.Count{{"unknown", 3}, {"UA", 2}}, s.ByCountry)
	assert.Equal(t, int64(1), s.NoRecord)
}

// More than ten groups: the ten biggest stay, the rest are one "other" line
// with their sum, and the order is stable.
func TestBuildSignupStats_FoldsTail(t *testing.T) {
	countries := []string{"AA", "AB", "AC", "AD", "AE", "AF", "AG", "AH", "AI", "AJ", "AK", "AL"}
	rows := make([]model.SignupRow, 0, len(countries))
	for _, c := range countries {
		rows = append(rows, model.SignupRow{CreatedAt: now, Signup: &authmodel.Signup{Country: c}})
	}
	s := model.BuildSignupStats(rows, now)
	require.Len(t, s.ByCountry, 11)
	assert.Equal(t, model.Count{Label: "other", N: 2}, s.ByCountry[10])
	assert.Equal(t, "AA", s.ByCountry[0].Label, "ties by label")
}
