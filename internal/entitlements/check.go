package entitlements

import (
	"context"
	"fmt"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// Require implements Checker.
func (s *Service) Require(ctx context.Context, f Feature) error {
	acc, _, ok, err := s.account(ctx, true)
	if !ok {
		return err
	}
	switch f {
	case FeatureAPITokens:
		if !acc.Entitlements.CanAPITokens {
			return notIncluded(whosePlan(ctx, true, acc.Plan), "API tokens and MCP keys")
		}
	case FeaturePush:
		if !acc.Entitlements.Push {
			return notIncluded(whosePlan(ctx, true, acc.Plan), "push notifications")
		}
	}
	return nil
}

// CheckCount implements Checker.
func (s *Service) CheckCount(ctx context.Context, r Resource) error {
	acc, _, ok, err := s.account(ctx, r.personal())
	if !ok {
		return err
	}
	max, noun := resourceLimit(acc.Entitlements, r)
	if max == model.Unlimited {
		return nil
	}
	if max == 0 {
		return notIncluded(whosePlan(ctx, r.personal(), acc.Plan), noun)
	}
	var n int64
	where := "" // set when the list on the page shows only a part of what is counted
	if r.personal() {
		count, found := s.counts[r]
		if !found {
			return nil
		}
		n, err = count(ctx)
		if inShared(ctx) {
			where = " in all your tenants"
		}
	} else {
		count, found := s.tenantCounts[r]
		if !found {
			return nil
		}
		_, tenantIDs, perr := s.plans.Payer(ctx, tenant.Get(ctx))
		if perr != nil {
			return fmt.Errorf("tenants on the plan: %w", perr)
		}
		n, err = count(ctx, tenantIDs)
		where = acrossTenants(ctx, tenantIDs)
	}
	if err != nil {
		return fmt.Errorf("count %s: %w", r, err)
	}
	if n >= int64(max) {
		return errx.Forbidden(fmt.Sprintf("%s plan allows %d %s%s: remove one or upgrade", whosePlan(ctx, r.personal(), acc.Plan), max, noun, where))
	}
	return nil
}

// Spend implements Checker: a Reserve that is never given back.
func (s *Service) Spend(ctx context.Context, q Quota) error {
	_, err := s.Reserve(ctx, q)
	return err
}

// CheckStorage implements Checker.
func (s *Service) CheckStorage(ctx context.Context, addBytes int64) error {
	acc, _, ok, err := s.account(ctx, false)
	if !ok {
		return err
	}
	maxMB := acc.Entitlements.MaxStorageMB
	if maxMB == model.Unlimited {
		return nil
	}
	if maxMB == 0 {
		return notIncluded(whosePlan(ctx, false, acc.Plan), "file attachments")
	}
	if s.storageUsed == nil {
		return nil
	}
	_, tenantIDs, err := s.plans.Payer(ctx, tenant.Get(ctx))
	if err != nil {
		return fmt.Errorf("tenants on the plan: %w", err)
	}
	used, err := s.storageUsed(ctx, tenantIDs)
	if err != nil {
		return fmt.Errorf("measure attachment storage: %w", err)
	}
	if used+addBytes > int64(maxMB)<<20 {
		return errx.Forbidden(fmt.Sprintf("%s plan allows %d MB of files and pages%s (%d MB used): delete files or pages, or upgrade", whosePlan(ctx, false, acc.Plan), maxMB, acrossTenants(ctx, tenantIDs), used>>20))
	}
	return nil
}

// whosePlan names the plan in a refusal: a member of a shared tenant must see
// that the limit is the tenant's, which only its owner can raise.
func whosePlan(ctx context.Context, personal bool, plan model.Plan) string {
	if !personal && inShared(ctx) {
		return "this tenant's " + string(plan)
	}
	return "your " + string(plan)
}

// acrossTenants says in a refusal that more than this tenant is counted.
func acrossTenants(ctx context.Context, tenantIDs []string) string {
	switch {
	case len(tenantIDs) < 2:
		return ""
	case inShared(ctx):
		return " in all tenants of its owner"
	default:
		return " in all your tenants"
	}
}

// inShared reports whether the request works in a tenant that is not its person's.
func inShared(ctx context.Context) bool {
	id := tenant.Get(ctx)
	return actor.OwnerOr(ctx, id) != id
}

// notIncluded is the refusal for a feature or resource whose cap is zero.
func notIncluded(whose, what string) error {
	return errx.Forbidden(fmt.Sprintf("%s plan does not include %s: upgrade to use them", whose, what))
}
