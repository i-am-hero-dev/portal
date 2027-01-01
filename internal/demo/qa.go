package demo

import (
	"context"
	"fmt"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	authmw "iamhero.dev/internal/auth/middleware"
	authmodel "iamhero.dev/internal/auth/model"
	billingmodel "iamhero.dev/internal/billing/model"
	tenantmodel "iamhero.dev/internal/tenants/model"
	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// Tenants is what the accounts of a QA walk ask the tenant registry.
type Tenants interface {
	IsMember(ctx context.Context, tenantID, userID string) (bool, error)
	OwnerOf(ctx context.Context, tenantID string) (string, error)
}

// EnableQA opens the second account and GET /qa/identity. Only a throwaway app
// may call it: the config refuses the setting outside development and test.
// commit is what the binary says it was built at.
func (h *Handler) EnableQA(tenants Tenants, commit string) { h.qa, h.commit = tenants, commit }

// account is the user that this request signs in as. Without QA there is one
// account and ?as= means nothing, as on the public demo.
func (h *Handler) account(c fiber.Ctx) (string, error) {
	if h.qa == nil {
		return demomode.UserID, nil
	}
	switch as := c.Query("as"); as {
	case "", demomode.AsOwner:
		return demomode.UserID, nil
	case demomode.AsMember:
		return demomode.MemberID, nil
	default:
		return "", errx.NotFound("this app has no demo account of that name")
	}
}

// enterTenant puts the session of the member into the demo tenant.
func (h *Handler) enterTenant(c fiber.Ctx, userID string) error {
	if userID == demomode.UserID {
		return nil
	}
	return authmw.SwitchTenant(c.Context(), session.FromContext(c), h.qa, userID, demomode.UserID)
}

// Identity is what the app says about itself and about who asks.
type Identity struct {
	Commit string `json:"commit"` // what the binary was built at
	User   string `json:"user"`   // the id of the signed-in user
	Role   string `json:"role"`   // their role in the tenant they work in
}

// identity answers GET /qa/identity.
func (h *Handler) identity(c fiber.Ctx) error {
	userID, tenantID := authmw.GetUserIDFromSession(c), tenant.Get(c.Context())
	if userID == "" || tenantID == "" {
		return errx.Unauthorized("sign in first")
	}
	owner, err := h.qa.OwnerOf(c.Context(), tenantID)
	if err != nil {
		return err
	}
	role := demomode.AsMember
	if owner == userID {
		role = demomode.AsOwner
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.JSON(Identity{Commit: h.commit, User: userID, Role: role})
}

// SeedMember upserts the second account and its membership of the demo tenant.
func (r *Resetter) SeedMember(ctx context.Context) error {
	id, err := bson.ObjectIDFromHex(demomode.MemberID)
	if err != nil {
		return fmt.Errorf("demo member id: %w", err)
	}
	owner, err := bson.ObjectIDFromHex(demomode.UserID)
	if err != nil {
		return fmt.Errorf("demo user id: %w", err)
	}
	now, upsert := r.now(), options.Replace().SetUpsert(true)
	user := authmodel.User{
		ID: id, TenantID: demomode.MemberID, Email: demomode.MemberEmail, DisplayName: demomode.MemberDisplayName,
		Tier: string(billingmodel.TierFree), CreatedAt: now, UpdatedAt: now,
		Preferences: authmodel.Preferences{Theme: authmodel.ThemeSystem},
	}
	if _, err = r.ses.Collection("users").ReplaceOne(ctx, bson.D{{Key: "_id", Value: id}}, user, upsert); err != nil {
		return fmt.Errorf("upsert demo member: %w", err)
	}
	// tenant_members is cross-tenant by nature: its key is the pair.
	_, err = r.ses.Collection("tenant_members").UpdateOne(ctx,
		bson.D{{Key: "tenantID", Value: owner}, {Key: "userID", Value: id}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "role", Value: tenantmodel.RoleMember}, {Key: "joinedAt", Value: now}}}, {Key: "$unset", Value: bson.D{{Key: "leftAt", Value: ""}, {Key: "leftBy", Value: ""}}}},
		options.UpdateOne().SetUpsert(true))
	if err != nil {
		return fmt.Errorf("upsert membership of the demo member: %w", err)
	}
	return nil
}
