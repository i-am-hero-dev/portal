package views

import (
	"strconv"
	"strings"

	"iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// typeLabel names a project type for display.
func typeLabel(t string) string {
	switch t {
	case "sequential":
		return "sequential"
	case "single_action":
		return "single actions"
	default:
		return "parallel"
	}
}

// statusText and statusClass show a project status as a coloured chip.
func statusText(st string) string { return strings.ReplaceAll(st, "_", " ") }

func statusClass(st string) string {
	switch st {
	case "on_hold":
		return "t-s-amber"
	case "done":
		return "t-s-green"
	case "dropped":
		return "t-c-gray"
	default:
		return "t-s-ink"
	}
}

// firstLine is the description's first line; the row (.t-prj-name) clips
// it with CSS.
func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

// lastReviewed shows when the project was last marked reviewed.
func lastReviewed(p *model.Project) string {
	if p.LastReviewedAt == nil {
		return "never"
	}
	return p.LastReviewedAt.UTC().Format("2006-01-02")
}

// overviewUpdated is the "updated …" note next to the Overview heading;
// overviews written before the timestamp existed show nothing.
func overviewUpdated(p *model.Project) string {
	if p.OverviewUpdatedAt == nil {
		return ""
	}
	return "updated " + p.OverviewUpdatedAt.UTC().Format("2006-01-02 15:04") + " UTC"
}

// workflowLabel lists the project's task statuses in order. New projects
// store the default workflow explicitly, so nil and default look the same.
func workflowLabel(p *model.Project) string {
	wf := p.Settings.StatusWorkflow
	if wf == nil || len(wf.Statuses) == 0 {
		wf = taskmodel.DefaultWorkflow()
	}
	return statusText(strings.Join(wf.Statuses, " → "))
}

// projectsLabel is "1 project" / "3 projects".
func projectsLabel(n int) string {
	if n == 1 {
		return "1 project"
	}
	return strconv.Itoa(n) + " projects"
}

// projectTitle is the hover text of a project row: the name and the whole
// first line of the description the row may clip.
func projectTitle(name, desc string) string {
	if d := firstLine(desc); d != "" {
		return name + " · " + d
	}
	return name
}

// WatchdogSettingsView is the data of the session watchdog settings page.
type WatchdogSettingsView struct {
	ProjectID   string
	ProjectName string
	// Minutes is the stored limit as the field shows it ("" = the default).
	Minutes string
	Error   string
	// Saved shows "Saved" after a successful save.
	Saved bool
}

// SavedAs says what was saved, for the status next to the button.
func (v WatchdogSettingsView) SavedAs() string {
	if v.Minutes == "" {
		return "default (15 min)"
	}
	return v.Minutes + " min"
}
