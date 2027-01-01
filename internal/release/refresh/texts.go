package refresh

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/logctx"
)

// readTexts says of each commit whether it changes only texts, whether it surely
// has code, and whether the deploy ships any of it. What an earlier read found is
// kept, the last one only for the same list of paths. A merge is left out: readMerges looks into it.
func (a *Activity) readTexts(ctx context.Context, repo release.Repo, l *model.Line, commits []model.Commit) error {
	stored, err := a.Lines.Get(ctx, l.ProjectID)
	if err != nil {
		return err
	}
	list, err := a.deployPaths(ctx, repo, l)
	if err != nil {
		return err
	}
	listID := model.DeployPathsID(list)
	left := model.MaxTexts
	for i := range commits {
		c := &commits[i]
		if len(c.Parents) != 1 {
			continue
		}
		if at := stored.Find(c.SHA); at >= 0 && stored.Commits[at].FilesRead {
			s := &stored.Commits[at]
			c.FilesRead, c.TextOnly, c.CodeRead, c.HasCode = true, s.TextOnly, s.CodeRead, s.HasCode
			if s.CodeRead && (s.TextOnly || s.DeployPaths == listID) {
				c.NotInDeploy, c.DeployPaths = s.NotInDeploy, s.DeployPaths
				continue
			}
		}
		if left == 0 {
			continue
		}
		left--
		files, all, err := repo.Files(ctx, c.SHA)
		var limited interface{ RetryAfter() time.Duration }
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.As(err, &limited) {
			return err
		}
		if err != nil {
			// Until it is read the commit counts as code; the next read tries again.
			logctx.L(ctx, a.Log).Warn("files of a commit not read", zap.String("repo", l.Repo), zap.String("commit", c.SHA), zap.Error(err))
			continue
		}
		c.FilesRead, c.TextOnly = true, all && model.TextOnly(files)
		c.CodeRead, c.HasCode = true, model.HasCode(files)
		c.NotInDeploy, c.DeployPaths = "", listID
		if all {
			c.NotInDeploy = model.NotInDeploy(files, list)
		}
	}
	return nil
}

// deployPaths are the paths that a deploy does not ship: those that the file of
// the repo names both on production and at the head. So a commit that nobody
// reviewed cannot free itself, and a path that is taken off counts at once.
func (a *Activity) deployPaths(ctx context.Context, repo release.Repo, l *model.Line) ([]model.DeployPath, error) {
	var both []model.DeployPath
	for i, sha := range []string{l.Production, l.Head} {
		body, found, err := repo.ReadFile(ctx, sha, model.DeployPathsFile)
		if err != nil {
			return nil, fmt.Errorf("what the deploy does not ship: %w", err)
		}
		if !found {
			return nil, nil
		}
		list, err := model.ParseDeployPaths(body)
		if err != nil {
			logctx.L(ctx, a.Log).Warn("every path counts for the release", zap.String("repo", l.Repo), zap.String("commit", sha), zap.Error(err))
			return nil, nil
		}
		if i == 0 {
			both = list
			continue
		}
		both = slices.DeleteFunc(both, func(p model.DeployPath) bool { return !slices.Contains(list, p) })
	}
	return both, nil
}
