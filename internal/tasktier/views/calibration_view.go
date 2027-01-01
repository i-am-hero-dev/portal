package views

import (
	"fmt"
	"net/url"

	"github.com/a-h/templ"

	taskmodel "iamhero.dev/internal/task/model"
	taskviews "iamhero.dev/internal/task/views"
	"iamhero.dev/internal/tiercalib"
	"iamhero.dev/pkg/utc"
)

// CalibrationView is what the calibration page of a project shows.
type CalibrationView struct {
	ProjectID, ProjectKey, ProjectName string
	Report                             tiercalib.Report
}

// CalibrationTasksView is one page of the tasks behind a number.
type CalibrationTasksView struct {
	ProjectID, ProjectName string
	Group                  tiercalib.Group
	Title                  string
	Rows                   []CalibrationRow // this page's tasks
	Total, Page, Pages     int
}

// pct is "n of total (x%)". With nothing to divide by it is a dash, and with
// none of them it says "none of N": a bare 0% would read as a measured rate.
func pct(n, total int) string {
	if total == 0 {
		return "—"
	}
	if n == 0 {
		return fmt.Sprintf("none of %d", total)
	}
	return fmt.Sprintf("%d of %d (%d%%)", n, total, (n*100+total/2)/total)
}

// taskHref is the task's page. The key is written by a person or an agent, so
// it is escaped as a path segment and the link always starts with a slash.
func taskHref(key string) templ.SafeURL {
	return templ.SafeURL("/t/" + url.PathEscape(key))
}

// calibHref is the list of a number's tasks. The project id is a validated
// hex id and the group is query-escaped, and the link starts with a slash.
func calibHref(projectID string, g tiercalib.Group, page int) templ.SafeURL {
	q := g.Query()
	if page > 1 {
		q += fmt.Sprintf("&p=%d", page)
	}
	return templ.SafeURL("/projects/" + url.PathEscape(projectID) + "/tiers/calibration/tasks?" + q)
}

func itoa(n int) string { return fmt.Sprint(n) }

// taskCount is "1 task" or "N tasks".
func taskCount(n int) string {
	if n == 1 {
		return "1 task"
	}
	return fmt.Sprintf("%d tasks", n)
}

// CalibrationRow is one task of the list: its key and, when the task is still
// there, its title and status.
type CalibrationRow struct {
	Key, Title string
	// StatusLabel and StatusDot are the status in words and its dot class
	// (the vocabulary of every task row); both empty when the task was not found.
	StatusLabel, StatusDot string
}

// CalibrationRows joins the page's keys with the tasks read for them. A key
// whose task is gone (deleted since the label or the report) stays in the list
// as a bare key, so the count on the page still adds up.
func CalibrationRows(keys []string, tasks []*taskmodel.Task) []CalibrationRow {
	byKey := make(map[string]*taskmodel.Task, len(tasks))
	for _, t := range tasks {
		byKey[t.Key] = t
	}
	out := make([]CalibrationRow, 0, len(keys))
	for _, k := range keys {
		row := CalibrationRow{Key: k}
		if t, ok := byKey[k]; ok {
			row.Title = t.Title
			row.StatusLabel, row.StatusDot = taskviews.StatusLook(t, utc.Now())
		}
		out = append(out, row)
	}
	return out
}
