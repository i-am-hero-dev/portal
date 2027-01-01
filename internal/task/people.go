package task

import "context"

// Person is one member of the tenant as the assignee picker shows them.
type Person struct {
	// ID is the user id (hex), what Task.AssigneeID stores.
	ID string
	// Name is the display name; never empty (a member without one is
	// shown as "member").
	Name string
}

// People is the directory of the people who can be assigned a task: the
// members of the current tenant. The tenants registry knows who belongs; the
// user records know the names. The hub joins them behind this interface so
// the task domain imports neither.
type People interface {
	// Members lists the members of the current tenant, name order.
	Members(ctx context.Context) ([]Person, error)
}

// Names reads names of people by user id, all in one read. Who has no name is left
// out. It does not check who asks: pass only ids that the reader's own space shows.
type Names interface {
	DisplayNames(ctx context.Context, ids []string) (map[string]string, error)
}
