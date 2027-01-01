package refresh

import (
	"context"
	"errors"
	"slices"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// checksKept is how long the checks of an older commit are kept before GitHub is
// asked again without a webhook, for one may get lost. It is shorter than the
// hour between two scheduled reads, so that each of them asks.
const checksKept = 50 * time.Minute

// readChecks fills the checks of the commits that were the head of the branch;
// the others cannot be the candidate. The newest are asked for on every read. An
// older one keeps what an earlier read found, however many commits came after
// it: a review may hold the rest for long, and then it is the one that ships. It
// is asked for again when a required check of it finished since.
func (a *Activity) readChecks(ctx context.Context, repo release.Repo, l *model.Line, commits []model.Commit) error {
	// Before the notes are read: one that comes during this read is newer.
	now := utc.Now()
	stored, err := a.Lines.Get(ctx, l.ProjectID)
	if err != nil {
		return err
	}
	heads, err := a.pullHeads(ctx, l, stored, commits)
	if err != nil {
		return err
	}
	newest := 0
	var noted, older []*model.Commit
	for i := len(commits) - 1; i >= 0; i-- {
		c := &commits[i]
		if !c.OnBranch || !l.WasHead(c.SHA) {
			continue
		}
		c.ChecksOf = heads[c.SHA]
		if newest < model.MaxChecked {
			newest++
			if c.Checks, c.ChecksOf, err = checksOf(ctx, repo, stored.Checks, c.SHA, heads[c.SHA]); err != nil {
				return err
			}
			c.ChecksRead, c.ChecksAt = true, now
			continue
		}
		if at := stored.Find(c.SHA); at >= 0 && stillCounts(stored, &stored.Commits[at], c) {
			s := &stored.Commits[at]
			c.ChecksOf = s.ChecksOf
			c.Checks, c.ChecksRead, c.ChecksAt, c.ChecksTried = s.Checks, s.ChecksRead, s.ChecksAt, s.ChecksTried
		}
		switch {
		case stored.CheckedSince(c):
			c.Checks, c.ChecksOf, c.ChecksRead = nil, heads[c.SHA], false // what is known is out of date
			noted = append(noted, c)
		case stored.RequiredSince(c), stored.NotesLostSince(c):
			c.Checks, c.ChecksOf, c.ChecksRead = nil, heads[c.SHA], false
			older = append(older, c)
		case !c.ChecksRead || now.Sub(c.ChecksAsked()) >= checksKept:
			older = append(older, c)
		}
	}
	// Those never asked for come first, then the ones asked for longest ago, so
	// every commit gets its turn.
	slices.SortStableFunc(older, func(x, y *model.Commit) int { return x.ChecksAsked().Compare(y.ChecksAsked()) })
	older = older[:min(len(older), model.MaxCheckedOlder)]
	for _, c := range slices.Concat(noted, older) {
		if err = a.readOlder(ctx, repo, l, stored.Checks, c, heads[c.SHA], now); err != nil {
			return err
		}
	}
	return nil
}

// pullHeads are the heads of the pull requests whose checks count, none when the
// project takes them from the branch. The setting is read now: l may be older.
func (a *Activity) pullHeads(ctx context.Context, l, stored *model.Line, commits []model.Commit) (map[string]string, error) {
	if stored.ChecksFrom != model.ChecksFromPull {
		return nil, nil //nolint:nilnil // no commit has one
	}
	return a.Heads.PullHeads(ctx, &model.Line{ProjectID: l.ProjectID, Repo: l.Repo, ChecksFrom: stored.ChecksFrom, Commits: commits})
}

// stillCounts reports whether the stored checks of a commit are of the one that c
// takes them from now. Green ones of the commit itself always count.
func stillCounts(l *model.Line, stored, c *model.Commit) bool {
	return stored.ChecksOf == c.ChecksOf || stored.ChecksOf == "" && release.AllGreen(l.Checks, stored.Checks)
}

// checksOf asks for the checks that count for the commit sha and says which commit they
// are of, "" for its own. Its own come first when they are all green, whatever the pull
// request says: they cover what lies below it too. head is the last commit of its pull
// request, "" when only its own count.
func checksOf(ctx context.Context, repo release.Repo, required []string, sha, head string) (checks []model.Check, of string, err error) {
	checks, err = repo.Checks(ctx, sha)
	if err != nil || head == "" || release.AllGreen(required, checks) {
		return checks, "", err
	}
	checks, err = repo.Checks(ctx, head)
	return newestRuns(checks), head, err
}

// newestRuns keeps the newest run of each name. A check of a pull request is run
// again on the same commit, so the last run counts, by the name alone: two workflows
// must not have a required check of the same name. A skipped one says
// nothing of the commit and stands only alone: GitHub makes one for each label that
// does not start the check.
func newestRuns(checks []model.Check) []model.Check {
	const skipped = "skipped"
	var out []model.Check
	for _, c := range checks {
		i := slices.IndexFunc(out, func(have model.Check) bool { return have.Name == c.Name })
		if i < 0 {
			out = append(out, c)
			continue
		}
		was, is := out[i].Conclusion == skipped, c.Conclusion == skipped
		if was && !is || was == is && c.ID > out[i].ID {
			out[i] = c
		}
	}
	return out
}

// readOlder asks for the checks of one older commit. One that GitHub does not
// answer about must not keep the whole branch from being read: the others get their turn
// first, and ChecksAt stays, for what is stored says nothing about the time since. head is as in
// checksOf: where c.Checks came from last time does not say where to look now.
func (a *Activity) readOlder(ctx context.Context, repo release.Repo, l *model.Line, required []string, c *model.Commit, head string, now time.Time) error {
	checks, of, err := checksOf(ctx, repo, required, c.SHA, head)
	if mustStop(ctx, err) {
		return err
	}
	if err != nil {
		c.ChecksTried = now
		if of != "" && c.ChecksOf == "" { // its own checks were read: they are not green any more
			c.Checks, c.ChecksOf, c.ChecksRead = nil, of, false
		}
		logctx.L(ctx, a.Log).Warn("checks of an older commit not read", zap.String("repo", l.Repo), zap.String("commit", c.SHA), zap.Error(err))
		return nil
	}
	c.Checks, c.ChecksOf, c.ChecksRead, c.ChecksAt = checks, of, true, now
	return nil
}

// mustStop: err ends the whole read, for its time is over or GitHub asks to wait.
func mustStop(ctx context.Context, err error) bool {
	var limited rateLimited
	return err != nil && (ctx.Err() != nil || errors.As(err, &limited))
}
