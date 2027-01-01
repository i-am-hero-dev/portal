package views

import (
	"strconv"
	"time"

	"iamhero.dev/internal/task/model"
)

// deferredOpen is how many of them show at once; the rest open with a click,
// so that a long list does not push the rest of the page away.
const deferredOpen = 8

// deferredSkip holds the live push while the card's help is open and while
// somebody types in a card below it, which a new row would move.
const deferredSkip = "gtd-changed|any|#project-deferred dialog[open], #agent-routes :is(input,select,textarea):focus, #task-tiers :is(input,select,textarea):focus"

// MaxDeferred is how many deferred tasks the project page lists.
const MaxDeferred = 100

// DeferredView is the "deferred" card of the project page.
type DeferredView struct {
	ProjectID string
	Rows      []DeferredRow
	// More: there are later ones than the MaxDeferred shown.
	More bool
}

// DeferredRow is one task that waits for its date.
type DeferredRow struct {
	Key, Title, Until, Reason string
}

// NewDeferredView builds the card from up to MaxDeferred+1 tasks.
func NewDeferredView(projectID string, tasks []*model.Task) *DeferredView {
	v := &DeferredView{ProjectID: projectID}
	if len(tasks) > MaxDeferred {
		tasks, v.More = tasks[:MaxDeferred], true
	}
	for _, t := range tasks {
		if t.DeferUntil != nil {
			v.Rows = append(v.Rows, DeferredRow{Key: t.Key, Title: t.Title, Until: deferDate(*t.DeferUntil), Reason: t.DeferReason})
		}
	}
	return v
}

func (v *DeferredView) first() []DeferredRow { return v.Rows[:min(deferredOpen, len(v.Rows))] }

func (v *DeferredView) rest() []DeferredRow { return v.Rows[len(v.first()):] }

func (v *DeferredView) restLabel() string {
	return strconv.Itoa(len(v.rest())) + " more, until " + v.rest()[0].Until + " or later"
}

// URL is the card's own address (refresh).
func (v *DeferredView) URL() string { return "/projects/" + v.ProjectID + "/deferred" }

// triggers: agents defer tasks while the page is open, so the card follows
// the live push, once the changes pause for 2 seconds. A date that arrives
// changes nothing by itself: the task leaves the card at the next refresh.
func (v *DeferredView) triggers() string {
	return "fresh-refresh, gtd-changed from:body delay:2s, poll-offline-5m from:body"
}

func (v *DeferredView) count() string {
	if v.More {
		return strconv.Itoa(MaxDeferred) + "+"
	}
	return strconv.Itoa(len(v.Rows))
}

// deferDate is the day, with the time (UTC) when the date has one.
func deferDate(t time.Time) string {
	t = t.UTC()
	if t.Hour() == 0 && t.Minute() == 0 {
		return t.Format(time.DateOnly)
	}
	return t.Format("2006-01-02 15:04 UTC")
}
