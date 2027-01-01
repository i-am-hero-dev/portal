package views

import (
	"strconv"
	"strings"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// heldOpen is how many tasks on hold show at once; the rest open with a click.
const heldOpen = 8

// MaxHeld is how many tasks on hold the project page lists.
const MaxHeld = 100

// heldSkip holds the live push while the card's help is open and while
// somebody types in a card below it, which a new row would move.
const heldSkip = "gtd-changed|any|#project-held dialog[open], #agent-routes :is(input,select,textarea):focus, #task-tiers :is(input,select,textarea):focus"

// HeldView is the "on hold" card of the project page.
type HeldView struct {
	ProjectID string
	Rows      []HeldRow
	Total     int
}

// HeldRow is one task on hold.
type HeldRow struct {
	Key, Title, Reason string
	Back               string // the workflow status it goes back to
}

// NewHeldView builds the card from the tasks on hold in their order. A task that
// held does not name went on in this very moment.
func NewHeldView(projectID string, tasks []*model.Task, held func(*model.Task) *task.Held) *HeldView {
	v := &HeldView{ProjectID: projectID}
	for _, t := range tasks {
		h := held(t)
		if h == nil || len(h.Reasons) == 0 {
			continue
		}
		v.Total++
		if len(v.Rows) < MaxHeld {
			v.Rows = append(v.Rows, HeldRow{Key: t.Key, Title: t.Title, Back: strings.ReplaceAll(t.WorkStatus(), "_", " "), Reason: holdWords(h.Reasons)})
		}
	}
	return v
}

func (v *HeldView) first() []HeldRow { return v.Rows[:min(heldOpen, len(v.Rows))] }

func (v *HeldView) rest() []HeldRow { return v.Rows[len(v.first()):] }

func (v *HeldView) restLabel() string { return strconv.Itoa(len(v.rest())) + " more" }

// URL is the card's own address (refresh).
func (v *HeldView) URL() string { return "/projects/" + v.ProjectID + "/held" }

// triggers: like the Deferred card, it follows the live push once the changes
// pause for 2 seconds.
func (v *HeldView) triggers() string {
	return "fresh-refresh, gtd-changed from:body delay:2s, poll-offline-5m from:body"
}
