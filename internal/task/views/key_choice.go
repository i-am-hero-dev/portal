package views

import "iamhero.dev/internal/task"

// KeyChoice is the chooser shown when a task key exists in more than one of
// the person's tenants.
type KeyChoice struct {
	Key     string
	Current string // the tenant the person is working in now, marked in the list
	Rows    []task.TenantTask
}

// NewKeyChoice builds the chooser data.
func NewKeyChoice(key, current string, rows []task.TenantTask) KeyChoice {
	return KeyChoice{Key: key, Current: current, Rows: rows}
}
