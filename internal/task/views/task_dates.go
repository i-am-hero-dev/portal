package views

import (
	"time"
)

// datesView is what TaskDates renders.
type datesView struct {
	Prefix string // "created" or "updated"
	Text   string // "created 2026-11-26 21:28" / "updated 21:55"
	ISO    string // the shown instant, for the relative mode in app.js
	Title  string // both dates in full
}

// sameInstant tolerates the few milliseconds between the two stamps a
// create writes.
const sameInstant = 2 * time.Second

func newDatesView(created, updated, now time.Time) datesView {
	const full = "2006-01-02 15:04"
	v := datesView{Title: "created " + created.Format(full) + " · updated " + updated.Format(full)}
	if updated.Sub(created) < sameInstant {
		v.Prefix, v.ISO = "created", created.UTC().Format(time.RFC3339)
		v.Text = "created " + created.Format(full)
		v.Title = "created " + created.Format(full) + " · never updated"
		return v
	}
	v.Prefix, v.ISO = "updated", updated.UTC().Format(time.RFC3339)
	layout := full
	if y, m, d := updated.Date(); y == now.Year() && m == now.Month() && d == now.Day() {
		layout = "15:04"
	}
	v.Text = "updated " + updated.Format(layout)
	return v
}
