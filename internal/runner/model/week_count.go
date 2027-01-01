package model

import (
	"time"
)

// WeekCountWeeks is how many weeks the Sessions page shows, this one included.
const WeekCountWeeks = 4

// WeekCount is one week of a tenant's runner-hosted sessions, by the week the
// session was made in. A session counts once in each column it belongs to.
type WeekCount struct {
	TenantID string    `bson:"tenantID"`
	Week     time.Time `bson:"week"` // Monday 00:00 UTC
	Sessions int       `bson:"sessions"`
	Failed   int       `bson:"failed"`  // ended failed
	Retried  int       `bson:"retried"` // went on after the owner's Retry
	Stalled  int       `bson:"stalled"` // raised a stall alert
}

// WeekStart is the Monday 00:00 UTC of the week t is in.
func WeekStart(t time.Time) time.Time {
	t = t.UTC()
	day := (int(t.Weekday()) + 6) % 7 // Monday = 0
	return time.Date(t.Year(), t.Month(), t.Day()-day, 0, 0, 0, 0, time.UTC)
}

// FirstCountedWeek is the oldest week that is counted and shown.
func FirstCountedWeek(now time.Time) time.Time {
	return WeekStart(now).AddDate(0, 0, -7*(WeekCountWeeks-1))
}

// FillWeeks lists the shown weeks, newest first, with zeros for a week
// without sessions. No sessions in any of them: nil.
func FillWeeks(stored []WeekCount, now time.Time) []WeekCount {
	if len(stored) == 0 {
		return nil
	}
	out := make([]WeekCount, WeekCountWeeks)
	for i := range out {
		out[i].Week = WeekStart(now).AddDate(0, 0, -7*i)
		for _, w := range stored {
			if w.Week.Equal(out[i].Week) {
				out[i] = w
			}
		}
	}
	return out
}
