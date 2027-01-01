package reaction

import (
	"context"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/taskkey"
)

// closedWork tells which reported commits only closed pull requests have. The plan at the end
// of a wait reviews none of them. The zero one has none.
type closedWork struct {
	rec    *deliverymodel.Delivery
	prs    []*deliverymodel.PR
	repos  []string // confirmed: what another repo's record says counts for nothing
	report bson.ObjectID
}

// closedSince are the pull requests of the task's branch that were closed after the report,
// whichever the timer of the plan was for. Who reports a commit of a closed one asks for it.
func closedSince(rec *deliverymodel.Delivery, report *taskmodel.Comment, head *Head, repos []string) closedWork {
	w := closedWork{rec: rec, repos: repos}
	if head == nil || !head.Quiet || report == nil {
		return w
	}
	w.report = report.ID
	for i := range rec.PRs {
		if pr := &rec.PRs[i]; pr.State == deliverymodel.PRClosed && !pr.Fork && w.confirmed(pr.Repo) &&
			pr.Branch == taskkey.Branch(rec.TaskKey) && !pr.ClosedBefore(report.CreatedAt) {
			w.prs = append(w.prs, pr)
		}
	}
	return w
}

func (w closedWork) confirmed(repo string) bool {
	return slices.Contains(w.repos, strings.ToLower(repo))
}

// link is the confirmed repo that the report links the commit to, "" for none: a link to
// any other repo says nothing.
func (w closedWork) link(ref *taskmodel.CommitRef) string {
	if linked := linkedRepo(ref); w.confirmed(linked) {
		return linked
	}
	return ""
}

// Skip is a commit that a plan left out because only closed pull requests have it, with what
// that was true of: the close gate takes it only while all of it still is.
type Skip struct {
	Repo   string        `bson:"repo"`
	SHA    string        `bson:"sha"`
	Report bson.ObjectID `bson:"report"` // the hand-over that named it
	Link   string        `bson:"link"`   // the confirmed repo that it linked the commit to, see link
	PRs    []int         `bson:"prs"`    // the closed pull requests of Repo that it came from
}

// skip is the evidence for leaving out sha of repo, from the pull requests that has picks.
func (w closedWork) skip(ref *taskmodel.CommitRef, repo, sha string, has func(*deliverymodel.PR) bool) Skip {
	s := Skip{Repo: strings.ToLower(repo), SHA: sha, Report: w.report, Link: w.link(ref)}
	for _, pr := range w.prs {
		if strings.EqualFold(pr.Repo, repo) && has(pr) {
			s.PRs = append(s.PRs, pr.Number)
		}
	}
	return s
}

// known finds a commit that the record has only in the closed ones. GitHub is not asked: other
// work must not wait for this commit, also where only GitHub knows that an open head has it.
// Only a full id: the first digits may as well begin a commit that nothing here has.
func (w closedWork) known(ref *taskmodel.CommitRef) (Skip, bool) {
	sha, linked := strings.ToLower(ref.SHA), w.link(ref)
	// Where a pull request that is not closed ever had it, only GitHub can say whether it still
	// does: the pushes of the record end at a forced one.
	open := slices.ContainsFunc(w.rec.PRs, func(pr deliverymodel.PR) bool { //nolint:gocritic // a few
		return pr.State != deliverymodel.PRClosed && w.confirmed(pr.Repo) && (linked == "" || strings.EqualFold(linked, pr.Repo)) && recorded(w.rec, &pr, sha)
	})
	if !gitsha.Full(sha) || open || w.alive(linked, sha) {
		return Skip{}, false
	}
	has := func(pr *deliverymodel.PR) bool { return recorded(w.rec, pr, sha) }
	for _, pr := range w.prs {
		if (linked == "" || strings.EqualFold(linked, pr.Repo)) && has(pr) {
			return w.skip(ref, pr.Repo, sha, has), true
		}
	}
	return Skip{}, false
}

// skipped: a plan left the commit of the report out as closed-only, and what it saw still
// holds: the same report, its pull requests still closed, and the commit no work again, or
// under a head that has its ok. of are the records of one review kind.
func skipped(of []Record, rec *deliverymodel.Delivery, report *taskmodel.Comment, repos []string, ref *taskmodel.CommitRef) bool {
	w := closedSince(rec, report, &Head{Quiet: true}, repos)
	closed := func(repo string, n int) bool {
		return slices.ContainsFunc(w.prs, func(pr *deliverymodel.PR) bool { return pr.Number == n && strings.EqualFold(pr.Repo, repo) })
	}
	holds := func(s Skip) bool {
		if s.Report != w.report || s.Link != w.link(ref) || !strings.EqualFold(s.SHA, ref.SHA) || len(s.PRs) == 0 ||
			slices.ContainsFunc(s.PRs, func(n int) bool { return !closed(s.Repo, n) }) {
			return false
		}
		// The repo it was found in too: a link may name another than the one that has it.
		return !w.alive(s.Link, s.SHA) && !w.alive(s.Repo, s.SHA) || w.reviewedAbove(of, s)
	}
	return slices.ContainsFunc(of, func(r Record) bool { //nolint:gocritic // a few
		return slices.ContainsFunc(of, func(now Record) bool { return !now.Stale && now.Repo == r.Repo }) &&
			slices.ContainsFunc(r.Skipped, holds)
	})
}

// reviewedAbove: the current head of a pull request that is not closed has the commit, and
// that head has an ok. What an earlier head had, its ok did not read.
func (w closedWork) reviewedAbove(of []Record, s Skip) bool {
	return slices.ContainsFunc(w.rec.PRs, func(pr deliverymodel.PR) bool { //nolint:gocritic // a few
		if pr.State == deliverymodel.PRClosed || !strings.EqualFold(pr.Repo, s.Repo) {
			return false
		}
		return w.hasNow(&pr, s.SHA) && slices.ContainsFunc(of, func(r Record) bool { //nolint:gocritic // a few
			return !r.Stale && r.State == StateOK && strings.EqualFold(r.Repo, s.Repo) && r.SHA == pr.HeadSHA
		})
	})
}

// hasNow: the commit is part of the pull request as it is: its head, what the pushes put below
// it, or what was merged. An earlier head says only where a commit came from.
func (w closedWork) hasNow(pr *deliverymodel.PR, sha string) bool {
	below, _ := w.rec.Trail(pr)
	// Where the row of a commit is missing the trail stops, but the row above still names it.
	named := slices.ContainsFunc(w.rec.Commits, func(c deliverymodel.Commit) bool { //nolint:gocritic // a few
		return c.Prev == sha && strings.EqualFold(c.Repo, pr.Repo) && slices.Contains(below, c.SHA)
	})
	return pr.HeadSHA == sha || slices.Contains(below, sha) || named ||
		pr.State == deliverymodel.PRMerged && slices.Contains(pr.Commits, sha)
}

// alive: the record has the commit on the default branch of the repo or in a pull request of
// it that is not closed. "" is any confirmed repo.
func (w closedWork) alive(repo, sha string) bool {
	in := func(r string) bool { return w.confirmed(r) && (repo == "" || strings.EqualFold(r, repo)) }
	return slices.ContainsFunc(w.rec.Commits, func(c deliverymodel.Commit) bool { //nolint:gocritic // at most MaxCommits
		return c.OnDefault && c.SHA == sha && in(c.Repo)
	}) || slices.ContainsFunc(w.rec.PRs, func(pr deliverymodel.PR) bool { //nolint:gocritic // a few
		// Merged and its list not read yet: what it ever had may be what was merged.
		unread := pr.State == deliverymodel.PRMerged && len(pr.Commits) == 0
		return pr.State != deliverymodel.PRClosed && in(pr.Repo) && (w.hasNow(&pr, sha) || unread && recorded(w.rec, &pr, sha))
	})
}

// recorded: the record has the commit in the pull request, now or before a push.
func recorded(rec *deliverymodel.Delivery, pr *deliverymodel.PR, sha string) bool {
	return slices.Contains(allOf(rec, pr), sha)
}

// allOf are the commits that the record has in the pull request.
func allOf(rec *deliverymodel.Delivery, pr *deliverymodel.PR) []string {
	all := slices.Clone(pr.Commits)
	for _, head := range headsOf(pr) {
		below, _ := rec.Trail(&deliverymodel.PR{Repo: pr.Repo, HeadSHA: head})
		all = append(append(all, head), below...)
	}
	return all
}

// headsOf are the last commits that the pull request has and had.
func headsOf(pr *deliverymodel.PR) []string {
	heads := slices.Clone(pr.OldHeads)
	if pr.HeadSHA != "" {
		heads = append(heads, pr.HeadSHA)
	}
	return heads
}

// closedOnly asks GitHub about a commit that the record does not place: it is under a head of
// a closed pull request, and neither on the default branch nor in one that is not closed.
func (p *Planner) closedOnly(ctx context.Context, tenantID string, w closedWork, repo, sha string) (bool, error) {
	if w.alive(repo, sha) {
		return false, nil
	}
	var closed []string
	for _, pr := range w.prs {
		if strings.EqualFold(pr.Repo, repo) {
			closed = append(closed, headsOf(pr)...)
		}
	}
	if in, err := p.partOf(ctx, tenantID, repo, sha, closed); err != nil || !in {
		return false, err
	}
	in, err := p.partOf(ctx, tenantID, repo, sha, append(w.others(repo), "")) // "" is the default branch
	return !in && err == nil, err
}

// others are the last commits of the pull requests of the repo that are not closed.
func (w closedWork) others(repo string) (heads []string) {
	for i := range w.rec.PRs {
		if pr := &w.rec.PRs[i]; pr.State != deliverymodel.PRClosed && pr.HeadSHA != "" && strings.EqualFold(pr.Repo, repo) {
			heads = append(heads, pr.HeadSHA)
		}
	}
	return heads
}
