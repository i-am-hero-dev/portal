package apps

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	authmodel "iamhero.dev/internal/auth/model"
	authstorage "iamhero.dev/internal/auth/storage"
	"iamhero.dev/internal/task"
	tenantservice "iamhero.dev/internal/tenants/service"
	tenantstorage "iamhero.dev/internal/tenants/storage"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// memberLabel is what a member with no display name is called in the
// assignee picker. The e-mail is never used: it is private to its owner.
const memberLabel = "member"

// memberLister lists the user ids (hex) of a tenant's members.
type memberLister interface {
	MemberIDs(ctx context.Context, tenantID string) ([]string, error)
}

// userFinder loads a user record.
type userFinder interface {
	FindByID(ctx context.Context, id string) (*authmodel.User, error)
}

// peopleDirectory answers "who can be assigned a task here": the members of
// the request's tenant (from the registry), with the names from their user
// records. It is the one place that joins the two, so the task domain knows
// neither.
type peopleDirectory struct {
	tenants memberLister
	users   userFinder
	log     *zap.Logger
}

var _ task.People = (*peopleDirectory)(nil)

// newPeopleDirectory builds the directory over its own handle on the tenant
// registry: the registry is only read here (members of a tenant), so it needs
// no wiring of its own beyond the session.
func newPeopleDirectory(ses *mg.Session, users *authstorage.MongoStorage, log *zap.Logger) (*peopleDirectory, error) {
	reg, err := tenantservice.New(tenantstorage.New(ses))
	if err != nil {
		return nil, fmt.Errorf("people directory: %w", err)
	}
	return &peopleDirectory{tenants: reg, users: users, log: log}, nil
}

// Members lists the members of the current tenant sorted by name. A member
// whose user record cannot be read is listed by the placeholder label
// rather than dropped: the task may already be assigned to them.
func (d *peopleDirectory) Members(ctx context.Context) ([]task.Person, error) {
	ids, err := d.tenants.MemberIDs(ctx, tenant.MustGet(ctx))
	if err != nil {
		return nil, err
	}
	out := make([]task.Person, 0, len(ids))
	for _, id := range ids {
		name := memberLabel
		u, uErr := d.users.FindByID(ctx, id)
		switch {
		case uErr != nil:
			logctx.L(ctx, d.log).Debug("assignee directory: user not readable", zap.String("userID", id), zap.Error(uErr))
		case strings.TrimSpace(u.DisplayName) != "":
			name = strings.TrimSpace(u.DisplayName)
		}
		out = append(out, task.Person{ID: id, Name: name})
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

// memberNames maps the current tenant's members to their names.
func memberNames(people task.People) func(ctx context.Context) (map[string]string, error) {
	return func(ctx context.Context) (map[string]string, error) {
		list, err := people.Members(ctx)
		if err != nil {
			return nil, err
		}
		out := make(map[string]string, len(list))
		for _, p := range list {
			out[p.ID] = p.Name
		}
		return out, nil
	}
}

// registerTokens registers the API tokens page, with the members' keys on it.
func registerTokens(r fiber.Router, d *routeDeps, log *zap.Logger) {
	h := tokenhandlers.New(d.tokenSvc, d.projSvc, log)
	h.SetMembers(d.memberKeys, memberNames(d.people))
	h.RegisterRoutes(r)
}
