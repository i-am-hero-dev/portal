// Package admin is the owner-only admin page. It is the one place that reads
// across accounts: every query here is explicit and read-only, and none of it
// goes through the tenant filter that guards the rest of the app. Access is
// decided in handlers (owner e-mail list + browser session), never here.
package admin

import (
	"context"
	"time"

	"iamhero.dev/internal/admin/model"
	bmodel "iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/entitlements"
)

// Storage reads across all accounts. The only write is SetRateTier, the one
// thing the owner may change from the page; plans and accounts stay untouched.
type Storage interface {
	// Summary counts everything; since starts the window of the "7d" numbers.
	Summary(ctx context.Context, since time.Time) (*model.Summary, error)
	// ListUsers returns up to limit users, newest first, whose e-mail
	// contains emailPart (all when empty).
	ListUsers(ctx context.Context, emailPart string, limit int) ([]model.User, error)
	// SignupRows reads when and how each live account signed up since from.
	SignupRows(ctx context.Context, from time.Time) ([]model.SignupRow, error)
	// RunnerCounts counts paired runners and those online at now.
	RunnerCounts(ctx context.Context, now time.Time) (model.RunnerCounts, error)
	// FailedRuns counts agent runs that failed at or after from.
	FailedRuns(ctx context.Context, from time.Time) (int64, error)
	// UserDetail reads one account with its sign-up record and counts; an
	// unknown, deleted or demo user is NotFound.
	UserDetail(ctx context.Context, userID string) (*model.UserDetail, error)
	// SetRateTier stores a user's request-rate level and returns the row.
	SetRateTier(ctx context.Context, userID string, tier bmodel.RateTier) (*model.User, error)
	// RateTierOf is the level of a tenant, for the request limiter.
	RateTierOf(ctx context.Context, tenantID string) (bmodel.RateTier, error)
}

// UsageReader reads one account's plan and today's use (the entitlements
// service reads the tenant from the context).
type UsageReader interface {
	Usage(ctx context.Context) (*entitlements.Usage, error)
}

// TemporalSampleReader reads the last background health observation from local storage.
type TemporalSampleReader interface {
	TemporalSample(ctx context.Context) (model.TemporalSample, error)
}

// Probe asks Temporal about the waiter and is used by the background sampler.
type Probe interface {
	// Waiter reports who polls the waiter's queue and when last.
	Waiter(ctx context.Context) (model.Waiter, error)
	// FailedWorkflows counts workflows that failed or timed out since from.
	FailedWorkflows(ctx context.Context, from time.Time) (int64, error)
	FailedMagicLinkMail(ctx context.Context, from time.Time) (int64, error)
}

// Service builds what the admin page shows and applies the owner's changes.
type Service interface {
	Summary(ctx context.Context) (*model.Summary, error)
	// Users lists accounts (newest first, capped) whose e-mail contains emailPart.
	Users(ctx context.Context, emailPart string) ([]model.User, error)
	// Signups is the Sign-ups panel: the last 30 days per day, by source and by country.
	Signups(ctx context.Context) (*model.SignupStats, error)
	// System is the System panel; a probe that cannot answer leaves its part
	// "unknown" instead of failing the page.
	System(ctx context.Context) (*model.System, error)
	// User is the detail page of one account, with its plan usage today when
	// the usage reader is set and answers.
	User(ctx context.Context, userID string) (*model.UserDetail, error)
	// SetRateTier validates tier ("simple" or "advanced") and stores it.
	SetRateTier(ctx context.Context, userID, tier string) (*model.User, error)
}
