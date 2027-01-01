// Package ghinstall binds GitHub App installations to tenants (HERO-116).
//
// A GitHub delivery names its installation; only tenants that proved they
// can access that installation receive its events. Without this, any tenant
// could register someone else's repo as a git_remote and read the commit and
// PR titles that mention its task keys.
//
// Proof: GitHub sends the browser back to the install callback with an OAuth
// code of the App. The server exchanges it for that person's user token and
// asks GitHub which installations the person can access
// (GET /user/installations). Only a listed installation is bound, to the
// tenant of the iamhero session. This works whatever way the person signs in
// to iamhero, and for installations on organisations.
package ghinstall

import (
	"context"
	"time"

	"iamhero.dev/pkg/errx"
)

// Errors a person can act on; the callback shows them.
var (
	ErrNoAccess      = errx.Forbidden("your GitHub account has no access to this installation of the App")
	ErrNotAdmin      = errx.Forbidden("only the owner of the GitHub account, or an admin of the organisation, can connect its App installation")
	ErrAlreadyBound  = errx.Conflict("this GitHub App installation is already connected to another account; disconnect it there first")
	ErrNotMember     = errx.Forbidden("you are no longer a member of this tenant")
	ErrBadCode       = errx.Validation("GitHub sign-in expired or was already used; open the install link again")
	ErrNotConfigured = errx.Internal("GitHub App is not configured on this server")
)

// Installation is one App installation bound to a tenant.
type Installation struct {
	TenantID       string    `bson:"tenantID"`
	OwnerID        string    `bson:"ownerID,omitempty"`
	InstallationID int64     `bson:"installationID"`
	AccountLogin   string    `bson:"accountLogin"` // user or organisation the App is installed on
	AccountType    string    `bson:"accountType"`  // "User" or "Organization"
	BoundBy        string    `bson:"boundBy"`      // GitHub login of the person who bound it
	BoundAt        time.Time `bson:"boundAt"`
}

// UserInstallation is an installation the signed-in GitHub user can access.
type UserInstallation struct {
	ID           int64
	AccountLogin string
	AccountType  string
	// IsOwner: the person owns the account the App is installed on (a User
	// installation on their own login) or is an active admin of the
	// organisation. A mere collaborator or org member sees the installation
	// in /user/installations too, but must not be able to claim it.
	IsOwner bool
}

// AppAPI talks to GitHub as the App's OAuth client.
type AppAPI interface {
	// UserInstallations exchanges the callback code for a user token and
	// returns the person's GitHub login and the installations they can access.
	UserInstallations(ctx context.Context, code string) (login string, list []UserInstallation, err error)
}

// Storage keeps the bindings.
type Storage interface {
	// Save binds the installation to the tenant in Installation. Re-saving for
	// the same tenant and person refreshes the row; a binding held by
	// another tenant or person cannot be taken over: Save returns ErrAlreadyBound (the unique
	// index on installationID decides, so two racing binds cannot both win).
	Save(ctx context.Context, in *Installation) error
	// Tenants returns the tenants bound to an installation. It is a
	// cross-tenant read for signed GitHub deliveries only.
	Tenants(ctx context.Context, installationID int64) ([]string, error)
	// AccountsOf lists the GitHub accounts person connected to the tenant.
	AccountsOf(ctx context.Context, tenantID, person string) ([]string, error)
	// Find returns the binding of an installation, nil when it has none. It is
	// a cross-tenant read: the caller compares the tenant.
	Find(ctx context.Context, installationID int64) (*Installation, error)
}
