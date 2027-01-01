// Package views renders the pace card of a project page: this week against the
// week before, from the row that the daily count stored.
package views

import (
	"fmt"
	"strconv"
	"time"

	"iamhero.dev/internal/pace/model"
)

// TooFew is what a cell says when the week has too few tasks for the number to mean
// anything (fewer than model.Min).
const TooFew = "too few to judge"

// Block is the data of the pace card. Counted false: no row was stored yet.
type Block struct {
	ProjectID string
	Counted   bool
	CountedAt time.Time
	// RepairsPct and TakenBack are the limits in use, the stored ones or the defaults.
	RepairsPct, TakenBack int
	Rows                  []Line
}

// Line is one number of the card: its value this week and the week before.
type Line struct {
	ID, Name   string
	This, Last Cell
}

// Cell is one value. Over: it is over the project's limit and is marked.
type Cell struct {
	Text string
	Over bool
	Dim  bool // too few to judge, or a part of the row above
	// Limit says which limit an Over cell passed, for its title.
	Limit string
}

// Stale: see model.Stale.
func (b Block) Stale(now time.Time) bool { return model.Stale(b.CountedAt, now) }

// CountedLabel is when the count ran, in UTC.
func (b Block) CountedLabel() string {
	return "counted " + b.CountedAt.UTC().Format("2 Jan 15:04") + " UTC"
}

// NewBlock builds the card from the stored row; row nil: not counted yet.
func NewBlock(projectID string, row *model.Row, repairsPct, takenBack int) Block {
	b := Block{ProjectID: projectID, RepairsPct: repairsPct, TakenBack: takenBack}
	if row == nil {
		return b
	}
	b.Counted, b.CountedAt = true, row.CountedAt
	both := func(id, name string, f func(w *model.Week) Cell) Line {
		return Line{ID: id, Name: name, This: f(&row.This), Last: f(&row.Before)}
	}
	b.Rows = []Line{
		both("done", "done", func(w *model.Week) Cell { return Cell{Text: strconv.Itoa(w.Done)} }),
		both("live", "to production, median", func(w *model.Week) Cell {
			if !w.EnoughTimed() || w.MedianHours == nil {
				return Cell{Text: TooFew, Dim: true}
			}
			return Cell{Text: hours(*w.MedianHours)}
		}),
		both("repairs", "repairs", func(w *model.Week) Cell {
			if !w.Enough {
				return Cell{Text: fmt.Sprintf("%d · %s", w.Repairs, TooFew), Dim: true}
			}
			return Cell{Text: fmt.Sprintf("%d · %s\u00a0%%", w.Repairs, percent(w.RepairsTenths())), Over: w.RepairsOver(repairsPct), Limit: fmt.Sprintf("over %d %%", repairsPct)}
		}),
		// Taken back is a plain count: a rollback matters also in a quiet week, so it is
		// marked whatever the number of done tasks.
		both("back", "taken back", func(w *model.Week) Cell {
			return Cell{Text: strconv.Itoa(w.TakenBack()), Over: w.TakenBackOver(takenBack), Limit: fmt.Sprintf("over %d", takenBack)}
		}),
		both("rolled", "· rolled back", func(w *model.Week) Cell { return Cell{Text: strconv.Itoa(w.Rollbacks), Dim: true} }),
		both("reopened", "· reopened", func(w *model.Week) Cell { return Cell{Text: strconv.Itoa(w.Reopened), Dim: true} }),
		both("notlive", "done, not live", func(w *model.Week) Cell { return Cell{Text: strconv.Itoa(w.NotLive)} }),
	}
	return b
}

// percent writes tenths of a percent: "50", "16.7".
func percent(tenths int) string {
	if tenths%10 == 0 {
		return strconv.Itoa(tenths / 10)
	}
	return fmt.Sprintf("%d.%d", tenths/10, tenths%10)
}

// hours says a duration of hours shortly: "40 min", "5.5 h", "3.2 d".
func hours(h float64) string {
	switch {
	case h < 1:
		return fmt.Sprintf("%.0f min", h*60)
	case h < 48:
		return fmt.Sprintf("%.1f h", h)
	default:
		return fmt.Sprintf("%.1f d", h/24)
	}
}

// URL is the address of the card.
func (b Block) URL() string { return "/projects/" + b.ProjectID + "/pace" }

// LimitsURL is the address of the page that sets the limits.
func (b Block) LimitsURL() string { return "/projects/" + b.ProjectID + "/settings/pace" }
