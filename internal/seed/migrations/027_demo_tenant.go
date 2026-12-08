package migrations

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/demo"
	"iamhero.dev/internal/seed"
	"iamhero.dev/pkg/mg"
)

// DemoTenant creates the shared demo account and its sample content
// (HERO-259): the demo user, a subscription on plan "demo", three projects,
// their tasks, an inbox and the scenario showcase.
//
// It is the same function the hourly reset runs (demo.Resetter.Reset), so the
// migration is idempotent by construction: it wipes the demo tenant's rows,
// then seeds. Re-running it on an environment where the demo already exists
// only puts the sample content back; it never touches another tenant.
func DemoTenant(session *mg.Session) seed.Migration {
	return seed.Migration{
		Version:     27,
		Description: "create the shared demo tenant (user, plan demo, sample content)",
		Up: func(ctx context.Context) error {
			r, err := demo.New(session, nil, zap.NewNop())
			if err != nil {
				return fmt.Errorf("init demo seed: %w", err)
			}
			return r.Reset(ctx)
		},
	}
}
