package migrations

import (
	"context"

	"iamhero.dev/internal/seed"
	"iamhero.dev/pkg/mg"
)

// ContextCleanup was a one-off data migration for the hosted instance
// (HERO-319): it applied the owner's review of their own contexts (which plain
// tags became topic:<name>, which were dropped or folded into another). It ran
// on iamhero.dev on 2026-12-08 and is recorded there as version 30.
//
// Its tag lists were one person's data, and on any other database they would
// have rewritten that database's own tags. So the version stays registered,
// keeping the migration numbering intact, and does nothing (HERO-321).
// Merging contexts of a live instance is the merge_contexts tool's job.
func ContextCleanup(_ *mg.Session) seed.Migration {
	return seed.Migration{
		Version:     30,
		Description: "contexts: one-off cleanup of the hosted instance (no-op elsewhere, HERO-319/321)",
		Up:          func(context.Context) error { return nil },
	}
}
