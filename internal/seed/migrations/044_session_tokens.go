package migrations

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/seed"
	"iamhero.dev/pkg/mg"
)

// SessionTokens sums what each session used so far. New uploads do it as they
// are stored. A session that has sums keeps them, so a re-run changes nothing.
func SessionTokens(session *mg.Session, log *zap.Logger) seed.Migration {
	return seed.Migration{
		Version:     44,
		Description: "sum the tokens of each agent session from its transcript",
		Up: func(ctx context.Context) error {
			n, err := storage.NewMongoStorage(session).FillSessionTokens(ctx)
			if err != nil {
				return fmt.Errorf("sum session tokens: %w", err)
			}
			log.Info("session tokens migration done", zap.Int("sessions", n))
			return nil
		},
	}
}
