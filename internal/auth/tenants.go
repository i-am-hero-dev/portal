package auth

import "context"

// TenantProvisioner makes the personal tenant of a user (the tenants
// registry). The auth service calls it for every user it creates, so the
// registry and the users never drift apart.
type TenantProvisioner interface {
	// EnsurePersonal is idempotent: calling it again for the same user is safe.
	EnsurePersonal(ctx context.Context, userID string) error
}
