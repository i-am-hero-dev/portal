// Package web renders the GTD pages (views, inbox, contexts, review) and
// the task GTD panel with Templ + HTMX.
package web

import (
	"net/url"
	"time"

	"iamhero.dev/internal/apps/assets/layouts"
	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	taskviews "iamhero.dev/internal/task/views"
)

// TaskRow is one task in a list.
type TaskRow struct {
	// Status is the workflow status, also of a task on hold (OnHold).
	ID, Key, Title, ProjectName, Status string
	OnHold                              bool
	// Type is the task type (bug, feature…); the row shows a marker for it.
	Type string
	// ParentID is set for subtasks; the list indents them under the parent.
	ParentID string
	// ProjectKey is shown as the inverted label ("HERO").
	ProjectKey string
	// StatusLabel is the status in words ("in progress"); StatusDot is the
	// CSS class of its coloured dot. An agent holding the task shows as
	// "claimed" with the agent's name in Agent.
	StatusLabel, StatusDot, Agent string
	Tags                          []taskmodel.TagPair
	Due, Defer                    *time.Time
	// Subtask draws the "└" marker. DueToday: due date falls on today and
	// is not overdue (amber chip).
	Flagged, Done, Overdue, DueToday, Repeats, Subtask bool
	// ConfirmClose is set when a checkoff was refused because subtasks are
	// open: the row shows it with a "Close anyway" button (HERO-131).
	ConfirmClose string
	// SubDone/SubTotal: done and all direct subtasks (exact, from a count
	// query); SubTotal 0 means the task has no subtasks and shows no counter.
	SubDone, SubTotal int
	// Live is the agent liveness of the task (hook events); nil when no
	// agent session was ever bound to it, so nothing is rendered.
	Live *taskviews.LivenessView
	// Delivery is the stage badge from the task's delivery record (HERO-101);
	// nil when the task has no record, so nothing is rendered.
	Delivery *taskviews.DeliveryView
	// Score is the scenario scorecard of the task's latest report
	// (HERO-141); nil for a task without scenarios or answers.
	Score *taskmodel.Scorecard
	// Blockers are the keys of open tasks this one waits on (DependsOn and
	// sibling BlockedBy); shown as "⛓ HERO-30" links.
	Blockers []string
	// Waits is what a task in review with an ok verdict still waits for
	// ("ok, waits for DEMO-12"); nil on every other row.
	Waits *taskmodel.ReviewWait
	// Hold is what else holds the task: neither in Waits nor in Blockers.
	Hold []taskmodel.HeldReason
	held []taskmodel.HeldReason // all of them
	// ParentKey is set on a subtask whose parent is not in the list (e.g.
	// the parent has open subtasks so it is not a next action): the row shows
	// "↳ HERO-29" instead of a "└" that points at nothing.
	ParentKey string
	// Orphan: a subtask listed without its parent (set by nestSubtasks).
	Orphan bool
	// Act is the decision icon set of a weekly-review row: "check" (back to
	// work) or "someday" (do it, drop). Empty on every other list.
	Act string
	// Age is how long a review row has waited ("13d"), shown muted in the
	// due column when the task has no due date; AgeTitle spells it out.
	Age, AgeTitle string
}

// rowURL is the address of an action that answers with the row again. On the
// weekly review it says so (review=1), or the row would come back without its
// decision icons and age.
func (r *TaskRow) rowURL(action string, query url.Values) string {
	if r.Act != "" {
		query.Set("review", "1")
	}
	return "/tasks/" + r.ID + "/" + action + "?" + query.Encode()
}

// Option is a select option.
type Option struct {
	Value, Label string
	Selected     bool
}

// TaskGroup is the rows of one project under a header row.
type TaskGroup struct {
	ProjectKey, ProjectName, Type string
	// ProjectID is the project's hex ID ("" for tasks without a project).
	ProjectID string
	// Sequential projects show "step N of M" with StepDone/StepTotal: done
	// and all top-level tasks of the project.
	Sequential          bool
	StepDone, StepTotal int
	Rows                []TaskRow
}

// Metric is one summary card above the Today list.
type Metric struct {
	Value       int
	Label, Href string
	Alert       bool // red value (overdue)
}

// FilterChip is one chip of the filter row: a link that narrows the list
// server-side with the existing query parameters.
type FilterChip struct {
	Label, Href, Class string
	Active             bool
}

// filtered reports a tier, a status, a context chip or "unclaimed" narrowing the list (any
// active chip but ALL): the empty text then says so instead of the view's
// own "Nothing due today." (HERO-283 review).
func (p *ViewPage) filtered() bool {
	if p.Tier != "" || p.byStatus() {
		return true
	}
	for _, c := range p.Chips {
		if c.Active && c.Label != "ALL" {
			return true
		}
	}
	return false
}

// byStatus: the status filter is on, some chip other than "any", the first.
func (p *ViewPage) byStatus() bool {
	return len(p.StatusChips) > 0 && !p.StatusChips[0].Active
}

// ViewPage is the data of a list page.
type ViewPage struct {
	Title    string
	Subtitle string
	Path     string // form action for the search box
	View     string
	// Count is the number of tasks listed; Groups holds them by project.
	Count  int
	Groups []TaskGroup
	// Chips is the filter row (ALL, contexts, unclaimed); the hidden
	// fields carry the other narrowing parameters through the search form.
	Chips []FilterChip
	// StatusChips is the status filter: ANY and one chip per status.
	StatusChips []FilterChip
	// TierChips is the second filter row: ALL, one chip per tier, unknown.
	// Empty when no listed task has a tier.
	TierChips []FilterChip
	// TierReading are the projects whose tier file is being read for the first
	// time while the list is narrowed by a tier: tasks of theirs may be missing.
	// UnknownHref is the same list narrowed to "unknown", where all of them are.
	TierReading []*projectmodel.Project
	UnknownHref string
	// TierGone: the saved tier of this perspective is no tier of any project.
	TierGone bool
	// Tier is the tier the list is narrowed to ("" = none).
	Tier   string
	Hidden map[string]string
	Search string
	Empty  string
	// CanSave offers "save as perspective" with the current filter.
	CanSave     bool
	FilterQuery string // tag/project/q of the current filter, for saving
	// PerspectiveID is set on a perspective page (offers delete).
	PerspectiveID string
	// Metrics are the summary cards; only Today fills them. Date is shown
	// in that panel's header.
	Metrics []Metric
	Date    string
	// LimitWarnings are the weekly-limit estimates of Claude profiles that may
	// run out before the reset; only Today fills them.
	LimitWarnings []string
	// Forecast is the 7-day planner strip; only Today fills it.
	Forecast []ForecastDay
	// Filtered are the questions sent back to the agents; only the questions
	// list has the panel (ShowFiltered), also while it is empty.
	Filtered     []filteredQuestion
	ShowFiltered bool
	// NewTaskHref shows a "New task" button when the list is one project's.
	NewTaskHref string
	// ProjectID/ProjectKey are set when the list is narrowed to one project:
	// the page then shows a "projects › KEY" breadcrumb and a link to the
	// project's finished tasks.
	ProjectID, ProjectKey string
	// ViewTitle is the view's own name ("All tasks") before the project key
	// is put in front of Title; the breadcrumb ends with it.
	ViewTitle string
	// Blocked is how many open tasks Next actions hides because they wait on
	// another open task; BlockedHref is /all with the same narrowing.
	Blocked     int
	BlockedHref string
	// LinkKey is set on the "tasks sharing a link" list: it holds finished
	// tasks too, so group headers count "tasks", not "open".
	LinkKey string
}

// SidebarFragment wraps the layouts data for the /gtd/sidebar endpoint.
type SidebarFragment = layouts.SidebarData
