package reaction

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/gitsha"
)

// work is what was handed over in one repo, the oldest commit first. heads are
// the commits that are the head of an open PR.
type work struct {
	repo    string
	commits []Commit
	heads   []string
	prs     map[string][]int // the open pull requests of the record by their last commit
	alone   []string         // the heads that nobody handed over
	left    []string         // reported, but pushed over, see pushedOver
	skipped []Skip           // reported in any repo, see closedWork
}

// piece is a commit that gets reviews of its own, with the commits it covers.
type piece struct {
	sha        string
	at         time.Time
	commits    []string
	newest     bool
	pushed     bool // Record.Pushed
	pr         int  // Record.PR
	quiet      bool // Record.Quiet
	forRelease bool // Record.ForRelease
}

// reviewed lists them: the newest commit with everything reported before it, and
// every other PR head, because each PR is merged by itself.
func (w *work) reviewed() []piece {
	c := w.commits[len(w.commits)-1]
	last := piece{sha: c.SHA, at: c.madeAt(), newest: true}
	var out []piece
	for _, c := range w.commits {
		if c.SHA != last.sha && slices.Contains(w.heads, c.SHA) {
			out = append(out, piece{sha: c.SHA, at: c.madeAt(), commits: []string{c.SHA}})
			continue
		}
		last.commits = append(last.commits, c.SHA)
	}
	return append(out, last)
}

func (w *work) add(c Commit) {
	if !slices.ContainsFunc(w.commits, func(o Commit) bool { return o.SHA == c.SHA }) {
		w.commits = append(w.commits, c)
	}
}

// handedOver finds the commits of the last hand-over, by repo: the ones its
// report names, and the heads of the task's open PRs. A head is newer than the
// report when the author pushed again, and it is what would be merged. With an
// ErrNoCommit it still returns the work it found. A pushed head that waits is left out, with
// the commits that it replaced or was made on.
func (p *Planner) handedOver(ctx context.Context, t *taskmodel.Task, head *Head) ([]*work, waiting, error) {
	rec, err := p.delivered(ctx, t)
	if err != nil {
		return nil, nil, err
	}
	repos, err := p.Settings.Repos(ctx, t.ProjectID)
	if err != nil {
		return nil, nil, fmt.Errorf("list the project's repos: %w", err)
	}
	report, err := p.Reports.LastHandOver(ctx, t.ID)
	if err != nil {
		return nil, nil, err
	}
	closed := closedSince(rec, report, head, repos)
	if head != nil && head.lapsed(rec) {
		head = nil // the open heads are found all the same, and wait their own time
	}
	waits, alone, err := p.waitingHeads(ctx, t, rec, report, head)
	if err != nil {
		return nil, nil, err
	}
	var all []*work
	in := func(repo string) *work {
		for _, w := range all {
			if w.repo == repo {
				return w
			}
		}
		all = append(all, &work{repo: repo})
		return all[len(all)-1]
	}
	var missing error
	left := map[string][]string{} // by repo
	var skips []Skip
	if report != nil && report.Report != nil {
		for i := range report.Report.Commits {
			ref := &report.Report.Commits[i]
			if skip, ok := closed.known(ref); ok {
				skips = append(skips, skip)
				continue
			}
			over, err := p.pushedOver(ctx, t.TenantID, ref.SHA, rec, repos)
			if err != nil {
				return nil, nil, err
			}
			if over != "" {
				left[over] = append(left[over], strings.ToLower(ref.SHA))
				continue
			}
			repo, c, err := p.find(ctx, t.TenantID, ref, repoHints(ref, rec, repos))
			if errors.Is(err, ErrNoCommit) {
				missing = errors.Join(missing, err)
				continue
			}
			if err != nil {
				return nil, nil, err
			}
			if held, werr := p.heldBack(ctx, t, waits, repo, c.SHA); werr != nil {
				return nil, nil, werr
			} else if held {
				continue
			}
			if gone, cerr := p.closedOnly(ctx, t.TenantID, closed, repo, c.SHA); cerr != nil {
				return nil, nil, cerr
			} else if gone {
				// Only GitHub places it: any closed one of the repo may be where it came from.
				skips = append(skips, closed.skip(ref, repo, c.SHA, func(*deliverymodel.PR) bool { return true }))
			} else {
				in(repo).add(c)
			}
		}
	}
	for _, h := range openHeads(rec, head, reportedIn(report)...) {
		if !slices.Contains(repos, h.Repo) || waits.leavesOut(rec, &h) {
			continue
		}
		c, err := p.Commits.Find(ctx, t.TenantID, h.Repo, h.SHA)
		if err != nil {
			err = fmt.Errorf("find %s in %s: %w", h.SHA, h.Repo, err)
			if !errors.Is(err, ErrNoCommit) {
				return nil, nil, err
			}
			missing = errors.Join(missing, err)
			continue
		}
		w := in(h.Repo)
		w.add(c)
		w.heads = append(w.heads, c.SHA)
		if alone.has(&h) {
			w.alone = append(w.alone, c.SHA)
		}
		w.prs = openAt(rec, w.repo)
	}
	for _, w := range all {
		w.left, w.skipped = left[w.repo], skips
		// Stable: commits of one second stay in the order they were reported.
		slices.SortStableFunc(w.commits, func(a, b Commit) int { return cmp.Compare(a.At.Unix(), b.At.Unix()) })
	}
	return all, waits, missing
}

// delivered is the delivery record of the task, an empty one when it has none.
func (p *Planner) delivered(ctx context.Context, t *taskmodel.Task) (*deliverymodel.Delivery, error) {
	rec, err := p.Deliveries.Find(ctx, t.ID)
	if errors.Is(err, delivery.ErrNotFound) {
		return &deliverymodel.Delivery{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the delivery record: %w", err)
	}
	return rec, nil
}

// openAt are the numbers of the open pull requests in the repo, by their last commit.
func openAt(rec *deliverymodel.Delivery, repo string) map[string][]int {
	at := map[string][]int{}
	for i := range rec.PRs {
		if pr := &rec.PRs[i]; pr.State == deliverymodel.PROpen && pr.HeadSHA != "" && strings.EqualFold(pr.Repo, repo) {
			at[pr.HeadSHA] = append(at[pr.HeadSHA], pr.Number)
		}
	}
	return at
}

// find looks for a reported commit in the repos it may be in, by its full id only: more
// than one commit can begin with the same digits, in one repo or in two, and nothing that
// GitHub or the task's record says shows that there is a single one.
func (p *Planner) find(ctx context.Context, tenantID string, ref *taskmodel.CommitRef, repos []string) (string, Commit, error) {
	sha := strings.ToLower(ref.SHA)
	if !gitsha.Full(sha) {
		return "", Commit{}, fmt.Errorf("%w: %s is only the first digits of a commit, and more than one can begin so: report the full id, 40 hex digits", ErrNoCommit, ref.SHA)
	}
	for _, repo := range repos {
		c, err := p.Commits.Find(ctx, tenantID, repo, sha)
		if errors.Is(err, ErrNoCommit) {
			continue
		}
		if err != nil {
			return "", Commit{}, fmt.Errorf("find %s in %s: %w", ref.SHA, repo, err)
		}
		return repo, c, nil
	}
	return "", Commit{}, fmt.Errorf("%w: %s (looked in: %s)", ErrNoCommit, ref.SHA, strings.Join(repos, ", "))
}

// linkedRepo is the repo that the URL of a reported commit names, "" without one.
func linkedRepo(ref *taskmodel.CommitRef) string {
	if u, err := url.Parse(ref.URL); err == nil && strings.EqualFold(u.Host, "github.com") {
		if parts := strings.Split(strings.Trim(u.Path, "/"), "/"); len(parts) >= 2 {
			return strings.ToLower(parts[0] + "/" + parts[1])
		}
	}
	return ""
}

// repoHints orders the project's confirmed repos by how likely they hold the
// commit: the one its URL names, the one GitHub told about, then the others.
// A repo that is not the project's is never read, whatever the report links to.
func repoHints(ref *taskmodel.CommitRef, rec *deliverymodel.Delivery, repos []string) []string {
	likely := []string{linkedRepo(ref)}
	for i := range rec.Commits {
		if SameCommit(rec.Commits[i].SHA, ref.SHA) {
			likely = append(likely, strings.ToLower(rec.Commits[i].Repo))
		}
	}
	var out []string
	for _, r := range append(likely, repos...) {
		if slices.Contains(repos, r) && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	return out
}
