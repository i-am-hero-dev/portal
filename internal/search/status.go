package search

import (
	"slices"
	"strings"

	taskmodel "iamhero.dev/internal/task/model"
)

// statusWord starts the part of a query that names a status: "status:hold".
const statusWord = "status:"

// SplitStatus takes the "status:" words out of a query. "status:in-progress" and
// "status:in_progress" are the same status; the last one named counts.
func SplitStatus(query string) (words, status string) {
	fields := strings.Fields(query)
	rest := slices.DeleteFunc(slices.Clone(fields), func(f string) bool {
		if len(f) <= len(statusWord) || !strings.EqualFold(f[:len(statusWord)], statusWord) {
			return false
		}
		status = strings.ReplaceAll(strings.ToLower(f[len(statusWord):]), "-", "_")
		return true
	})
	if status == "" {
		return query, ""
	}
	return strings.Join(rest, " "), status
}

// InStatus keeps the tasks with this status; "" keeps all.
func InStatus(tasks []*taskmodel.Task, status string) []*taskmodel.Task {
	if status == "" {
		return tasks
	}
	return slices.DeleteFunc(slices.Clone(tasks), func(t *taskmodel.Task) bool { return t.Status != status })
}
