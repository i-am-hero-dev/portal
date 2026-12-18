package task

import "context"

// TenantTask is a task a key names in one of the user's tenants: enough to
// offer it in a chooser and to open it after switching.
type TenantTask struct {
	TenantID   string
	TenantName string
	TaskID     string // hex id in that tenant
	Title      string
}

// KeyFinder looks a task key up across the tenants a user belongs to. Keys
// repeat across tenants (every workspace may have its own HERO), so a link
// "/t/HERO-12" can name a task in a tenant other than the current one.
//
// Only tenants the user is a member of are searched, and nothing is said about
// the others: a key that exists only elsewhere answers like an unknown key.
type KeyFinder interface {
	// FindTask lists the user's tenants where the key names a task, personal
	// tenant first. None is an empty list, not an error.
	FindTask(ctx context.Context, userID, key string) ([]TenantTask, error)
	// IsMember is the same membership check POST /tenants/switch uses.
	IsMember(ctx context.Context, tenantID, userID string) (bool, error)
}
