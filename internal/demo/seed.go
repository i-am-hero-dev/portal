package demo

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	authmodel "iamhero.dev/internal/auth/model"
	billingmodel "iamhero.dev/internal/billing/model"
	"iamhero.dev/pkg/demomode"
)

// seed writes the account records and then the sample content. It assumes the
// content collections are empty (Reset wiped them).
func (r *Resetter) seed(ctx context.Context) error {
	if err := r.seedAccount(ctx); err != nil {
		return err
	}
	b := newBuilder(r.now(), demomode.UserID)
	b.addWebsite()
	b.addHome()
	b.addLife()
	b.addInbox()
	if err := b.write(ctx, r.ses); err != nil {
		return fmt.Errorf("seed content: %w", err)
	}
	return nil
}

// seedAccount upserts the demo user and its subscription (plan "demo"). Both
// are upserts, not delete+insert: the sessions of visitors point at this user
// and must not see it vanish for a moment.
func (r *Resetter) seedAccount(ctx context.Context) error {
	id, err := bson.ObjectIDFromHex(demomode.UserID)
	if err != nil {
		return fmt.Errorf("demo user id: %w", err)
	}
	now := r.now()
	user := authmodel.User{
		ID: id, TenantID: demomode.UserID, Email: demomode.Email, DisplayName: demomode.DisplayName,
		Tier: string(billingmodel.TierFree), CreatedAt: now, UpdatedAt: now,
		Preferences: authmodel.Preferences{Theme: authmodel.ThemeSystem},
	}
	if _, uerr := r.ses.Collection("users").ReplaceOne(ctx, bson.D{{Key: "_id", Value: id}}, user,
		options.Replace().SetUpsert(true)); uerr != nil {
		return fmt.Errorf("upsert demo user: %w", uerr)
	}
	// The plan is what makes this account safe to expose: no tokens, runners,
	// webhooks or push and small daily caps (internal/billing/model/plan.go).
	_, err = r.ses.Collection("subscriptions").UpdateOne(ctx,
		bson.D{{Key: "tenantID", Value: demomode.UserID}},
		bson.D{
			{Key: "$set", Value: bson.D{
				{Key: "tier", Value: billingmodel.TierFree}, {Key: "plan", Value: billingmodel.PlanDemo},
				{Key: "changedAt", Value: now}, {Key: "updatedAt", Value: now},
			}},
			{Key: "$setOnInsert", Value: bson.D{{Key: "createdAt", Value: now}}},
		},
		options.UpdateOne().SetUpsert(true))
	if err != nil {
		return fmt.Errorf("upsert demo subscription: %w", err)
	}
	return nil
}
