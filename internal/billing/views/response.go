// Package views renders the billing page.
package views

import (
	"iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/entitlements"
)

// SubscriptionPageData is the data for the billing page.
type SubscriptionPageData struct {
	Subscription *model.Subscription
	Limits       model.TierLimits
	ProjectCount int64
	// Usage feeds the read-only "Plan & limits" panel (HERO-260); nil hides it.
	Usage *entitlements.Usage
}
