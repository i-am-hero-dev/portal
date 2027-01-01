package refresh

import (
	"context"
	"errors"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/logctx"
)

// readMerges says of each merge commit whether it only brings its parents
// together. What an earlier read found is kept.
func (a *Activity) readMerges(ctx context.Context, repo release.Repo, l *model.Line, commits []model.Commit) error {
	var stored *model.Line
	left := model.MaxMerges
	for i := range commits {
		c := &commits[i]
		if len(c.Parents) < 2 {
			continue
		}
		if stored == nil {
			var err error
			if stored, err = a.Lines.Get(ctx, l.ProjectID); err != nil {
				return err
			}
		}
		if at := stored.Find(c.SHA); at >= 0 && stored.Commits[at].MergeRead {
			c.MergeRead, c.CleanMerge = true, stored.Commits[at].CleanMerge
			continue
		}
		if left == 0 {
			continue
		}
		left--
		ancestor := ""
		if len(c.Parents) == 2 {
			ancestor = model.CommonAncestor(commits, l.Base, c.Parents[0], c.Parents[1])
		}
		clean, err := repo.CleanMerge(ctx, c.SHA, c.Parents, ancestor)
		var limited interface{ RetryAfter() time.Duration }
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.As(err, &limited) {
			return err
		}
		if err != nil {
			// One merge that GitHub cannot compare must not stop the whole read. It
			// holds the release, and the next read tries again.
			logctx.L(ctx, a.Log).Warn("merge not compared with its parents", zap.String("repo", l.Repo), zap.String("commit", c.SHA), zap.Error(err))
			continue
		}
		c.MergeRead, c.CleanMerge = true, clean
	}
	return nil
}
