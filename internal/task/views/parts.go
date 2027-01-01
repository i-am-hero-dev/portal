package views

import "strings"

// Part is a card of the task page that loads after the page and later
// refreshes itself by its own route.
type Part struct {
	Slot string // id of the card's element, also of its empty place on a fresh page
	Path string // its route after /tasks/:id/
	Name string // what a failure line calls it: "Couldn't load <Name>"
}

// URL is the card's own route for one task.
func (p Part) URL(taskID string) string { return "/tasks/" + taskID + "/" + p.Path }

// partGroups are the cards that a fresh task page asks for together, one
// request a group (/tasks/:id/parts/<group>): each request of a page costs a
// session check and a load of the task. Only the first load is grouped; a live
// push still refreshes its one card. A group is read one card after another,
// so it stays small enough to answer in 80 ms. The questions to the owner ask
// for themselves: a failed group must not hide one that waits for an answer.
var partGroups = map[string][]Part{
	"details": {
		{"task-delivery", "delivery", "the delivery line"},
		{"task-tags", "tags", "the tags"},
		{"task-runs", "runs", "the agent runs"},
		{"task-reactions", "reactions", "the automatic reviews"},
		{"task-runlog", "runs/log", "the run log"},
		{"task-tier-row", "tier/row", "the tier"},
		{"task-estimate", "estimate", "the cost estimate"},
		{"task-spend", "spend", "the spend"},
		{"task-checks", "checks", "the checks"},
		{"task-source", "source", "the source"},
		{"task-live", "live", "the agent activity"},
	},
	"panels": {
		{"task-review", "review", "the review"},
		{"task-scenarios", "scenarios", "the scenarios"},
		{"task-report", "report", "the report"},
		{"task-links", "links", "the links"},
		{"task-attachments", "attachments", "the files"},
		{"task-pages", "pages", "the pages"},
	},
	"schedule": {
		{"gtd-schedule", "gtd/summary", "the schedule"},
		{"task-sched", "scheduled-messages", "the scheduled messages"},
	},
}

// PartGroups lists the groups.
func PartGroups() map[string][]Part { return partGroups }

// groupFail starts the failure line of a group: it names what is missing.
var groupFail = map[string]string{
	"details":  "Couldn't load the tags, runs, checks and other details",
	"panels":   "Couldn't load the report, scenarios, links and files",
	"schedule": "Couldn't load the schedule and scheduled messages",
}

// partSlots is the hx-select-oob value of a group: every card of the answer
// goes to the place with its id.
func partSlots(group string) string {
	ids := make([]string, 0, len(partGroups[group]))
	for _, p := range partGroups[group] {
		ids = append(ids, "#"+p.Slot)
	}
	return strings.Join(ids, ",")
}
