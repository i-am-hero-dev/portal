package model

import (
	"sort"
	"strings"
	"time"

	authmodel "iamhero.dev/internal/auth/model"
)

// SignupDays is how many days the Sign-ups panel looks back, today included.
const SignupDays = 30

// maxGroups is how many sources or countries the panel names; the rest are
// folded into one "other" line so the panel stays short.
const maxGroups = 10

// Labels for a sign-up with nothing to group by.
const (
	labelDirect   = "direct"
	labelNoRecord = "no record"
	labelUnknown  = "unknown"
	labelOther    = "other"
)

// SignupRow is what the panel needs of one account: when it was made and its
// sign-up record (nil for accounts made before the record existed).
type SignupRow struct {
	CreatedAt time.Time
	Signup    *authmodel.Signup
}

// DayCount is the number of sign-ups on one UTC day.
type DayCount struct {
	Day time.Time
	N   int64
}

// Count is one group of the panel: a source or a country and its sign-ups.
type Count struct {
	Label string
	N     int64
}

// SignupStats is the Sign-ups panel: sign-ups per day for the last SignupDays
// days (every day present, zero when nobody signed up), and the same sign-ups
// grouped by source and by country.
type SignupStats struct {
	// Since is the first day shown (00:00 UTC).
	Since time.Time
	Total int64
	// Days runs from Since to today, oldest first.
	Days []DayCount
	// BySource and ByCountry are the biggest groups first, ties by label.
	BySource, ByCountry []Count
	// NoRecord is how many of the Total have no sign-up record at all.
	NoRecord int64
}

// SignupWindowStart is 00:00 UTC of the first of the SignupDays days that end
// with the day of now.
func SignupWindowStart(now time.Time) time.Time {
	d := now.UTC()
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -(SignupDays - 1))
}

// BuildSignupStats folds rows into the panel. Rows outside the window are
// ignored, so the storage may read a little more than it needs.
func BuildSignupStats(rows []SignupRow, now time.Time) SignupStats {
	out := SignupStats{Since: SignupWindowStart(now), Days: make([]DayCount, SignupDays)}
	for i := range out.Days {
		out.Days[i].Day = out.Since.AddDate(0, 0, i)
	}
	end := out.Since.AddDate(0, 0, SignupDays)
	sources, countries := map[string]int64{}, map[string]int64{}
	for _, r := range rows {
		at := r.CreatedAt.UTC()
		if at.Before(out.Since) || !at.Before(end) {
			continue
		}
		out.Days[int(at.Sub(out.Since)/(24*time.Hour))].N++
		out.Total++
		if r.Signup == nil {
			out.NoRecord++
		}
		sources[sourceLabel(r.Signup)]++
		countries[countryLabel(r.Signup)]++
	}
	out.BySource, out.ByCountry = topCounts(sources), topCounts(countries)
	return out
}

// sourceLabel is where a sign-up came from: the utm_source when the visit
// carried one, else the referrer's host, else "direct". The text came from the
// visitor's browser, so it is only ever shown escaped.
func sourceLabel(s *authmodel.Signup) string {
	if s == nil {
		return labelNoRecord
	}
	if u := strings.ToLower(strings.TrimSpace(s.UTMSource)); u != "" {
		return cut(u, 40)
	}
	if h := strings.ToLower(referrerHost(s.Referrer)); h != "" {
		return h
	}
	return labelDirect
}

// countryLabel is the two-letter country of the record in upper case; a
// record without one, or no record, is "unknown".
func countryLabel(s *authmodel.Signup) string {
	if s == nil {
		return labelUnknown
	}
	if c := strings.ToUpper(strings.TrimSpace(s.Country)); c != "" {
		return cut(c, 8)
	}
	return labelUnknown
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// topCounts sorts groups biggest first (ties by label, so the order is the
// same on every load) and folds everything past maxGroups into "other".
func topCounts(m map[string]int64) []Count {
	list := make([]Count, 0, len(m))
	for label, n := range m {
		list = append(list, Count{Label: label, N: n})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].N != list[j].N {
			return list[i].N > list[j].N
		}
		return list[i].Label < list[j].Label
	})
	if len(list) <= maxGroups {
		return list
	}
	var rest int64
	for _, c := range list[maxGroups:] {
		rest += c.N
	}
	return append(list[:maxGroups:maxGroups], Count{Label: labelOther, N: rest})
}
