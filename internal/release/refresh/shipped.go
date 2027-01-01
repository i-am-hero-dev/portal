package refresh

import (
	"context"

	"go.uber.org/zap"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/logctx"
)

// readShipped lists what production is built on, once per release or rollback.
// Without the list no commit is called released; the candidate does not need it,
// so a failure does not keep the branch from being read. The next read asks again.
func (a *Activity) readShipped(ctx context.Context, repo release.Repo, l *model.Line) error {
	if l.ShippedIn == l.Production {
		return nil
	}
	shas, err := repo.History(ctx, l.Production, model.MaxShipped)
	if mustStop(ctx, err) {
		return err
	}
	if err != nil {
		logctx.L(ctx, a.Log).Warn("commits of production not read", zap.String("repo", l.Repo), zap.String("commit", l.Production), zap.Error(err))
		return nil
	}
	l.Shipped, l.ShippedIn = shas, l.Production
	return nil
}
