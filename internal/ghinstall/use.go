package ghinstall

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// Why a connection may not be used.
var (
	// ErrTokenNotCached is a token that a Git operation should have left in the shared cache.
	ErrTokenNotCached = errx.Conflict("the cached GitHub token is unavailable, retry the operation")
	ErrNotBound       = errx.Forbidden("this GitHub App installation is not connected to this account")
	ErrNotLent        = errx.Forbidden("this repo's GitHub connection belongs to another member; they can allow it for this repo in the project's run defaults")
)

// Use says on whose behalf a connection is about to be used, and where.
type Use struct {
	TenantID string
	// PersonID is whose agent run asks; "" = nobody's, e.g. auto-merge.
	PersonID string
	// ProjectID is the project worked in; zero = none in particular.
	ProjectID bson.ObjectID
	// policyRead: iamhero itself reads the repo to judge the tenant's shared
	// work, see PolicyRead.
	policyRead bool
}

// PolicyRead is for iamhero itself reading a repo's rules or a pull request's
// file list to judge shared work. It needs only the tenant's binding, so use it
// with read-only tokens and never on behalf of a member's machine.
func PolicyRead(tenantID string) *Use { return &Use{TenantID: tenantID, policyRead: true} }

// Lending says whether person lets the other members' runs and auto-merge act
// through their GitHub connection in a repo (owner/name) of a project.
type Lending interface {
	LendsGitHub(ctx context.Context, tenantID, person string, projectID bson.ObjectID, repo string) (bool, error)
}

// Members says whether a person belongs to a tenant.
type Members interface {
	IsMember(ctx context.Context, tenantID, userID string) (bool, error)
}

// find is the binding of an installation, nil when it has none or the person
// who connected it is no longer a member of the tenant: the permission ends
// with the membership, before the row is removed (Disconnect).
func (s *Service) find(ctx context.Context, installationID int64) (*Installation, error) {
	in, err := s.store.Find(ctx, installationID)
	if err != nil || in == nil {
		return nil, err
	}
	ok, err := s.members.IsMember(ctx, in.TenantID, in.Owner())
	if err != nil {
		return nil, fmt.Errorf("owner of the github connection: %w", err)
	}
	if !ok {
		return nil, nil //nolint:nilnil // as good as not bound
	}
	return in, nil
}

// Owner is the person the connection belongs to; a binding from before shared
// tenants belongs to the person whose tenant it is.
func (in *Installation) Owner() string {
	if in.OwnerID == "" {
		return in.TenantID
	}
	return in.OwnerID
}

// MayUse returns nil when the installation may be used in repo for u: always
// by its owner, by others only where the owner allowed it in the project.
func (s *Service) MayUse(ctx context.Context, installationID int64, repo string, u *Use) error {
	in, err := s.find(ctx, installationID)
	if err != nil {
		return err
	}
	if in == nil || u.TenantID == "" || in.TenantID != u.TenantID {
		return ErrNotBound
	}
	person := u.PersonID
	if person == "" {
		person = u.TenantID // in a personal tenant nobody else could have asked
	}
	if u.policyRead || person == in.Owner() {
		return nil
	}
	if u.ProjectID.IsZero() {
		return ErrNotLent
	}
	lent, err := s.lending.LendsGitHub(ctx, u.TenantID, in.Owner(), u.ProjectID, repo)
	if err != nil {
		return fmt.Errorf("github connection of the project: %w", err)
	}
	if !lent {
		return ErrNotLent
	}
	return nil
}

// SharesIssues reports whether every member of the tenant may read the new
// issues and PRs of the repo: its connection's owner added the repo to the
// project (u.PersonID, "" = not on record), or ticked it there like for MayUse.
func (s *Service) SharesIssues(ctx context.Context, installationID int64, repo string, u *Use) (bool, error) {
	in, err := s.find(ctx, installationID)
	if err != nil {
		return false, err
	}
	if in == nil || u.TenantID == "" || in.TenantID != u.TenantID {
		return false, nil
	}
	if u.PersonID != "" && u.PersonID == in.Owner() {
		return true, nil
	}
	lent, err := s.lending.LendsGitHub(ctx, u.TenantID, in.Owner(), u.ProjectID, repo)
	if err != nil {
		return false, fmt.Errorf("github connection of the project: %w", err)
	}
	return lent, nil
}

// Accounts are the GitHub accounts whose connection the person behind ctx can
// open to other members; none in a personal tenant, which has no others.
func (s *Service) Accounts(ctx context.Context) ([]string, error) {
	tid := tenant.MustGet(ctx)
	person := actor.OwnerOr(ctx, tid)
	if person == tid {
		return nil, nil
	}
	return s.store.AccountsOf(ctx, tid, person)
}
