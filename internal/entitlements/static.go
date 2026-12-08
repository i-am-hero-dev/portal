package entitlements

import (
	"context"

	"iamhero.dev/internal/billing/model"
)

// StaticPlan is a PlanSource that puts every tenant on one plan. It is for
// tests of the creation points (a demo-plan Service refuses what demo may
// not do) and for local tools; production reads plans from billing.
type StaticPlan model.Plan

var _ PlanSource = StaticPlan("")

// PlanOf implements PlanSource.
func (p StaticPlan) PlanOf(context.Context, string) (model.Plan, error) {
	return model.Plan(p), nil
}
