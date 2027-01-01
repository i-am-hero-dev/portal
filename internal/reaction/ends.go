package reaction

import (
	"context"
	"fmt"
	"slices"
	"strings"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/taskkey"
)

// end is one thing of a hand-over that needs a review: an open pull request, or with pr 0
// the commits that belong to none. A review of any of shas will do.
type end struct {
	pr   int
	shas []string
}

func (e *end) name() string {
	last := e.shas[len(e.shas)-1]
	last = last[:min(8, len(last))]
	if e.pr == 0 {
		return "commit " + last
	}
	return fmt.Sprintf("pull request #%d (%s)", e.pr, last)
}

// pull is an open pull request with the commits that it ended with before.
type pull struct {
	*deliverymodel.PR
	old []string
}

// endedWith: the commit, maybe only its first digits, is or was the last one of it.
func (o *pull) endedWith(sha string) bool {
	is := func(s string) bool { return SameCommit(s, sha) }
	return is(o.HeadSHA) || slices.ContainsFunc(o.old, is)
}

// ends are what a review has to read of the hand-over: each open pull request that its
// report is about, by its last commit or the newest that the report names of it, and its
// other commits. A report without commits is about all open pull requests.
func (p *Planner) ends(ctx context.Context, t *taskmodel.Task, reports []*taskmodel.Comment) ([]end, error) {
	rec, err := p.delivered(ctx, t)
	if err != nil {
		return nil, err
	}
	repos, err := p.Settings.Repos(ctx, t.ProjectID)
	if err != nil {
		return nil, fmt.Errorf("list the project's repos: %w", err)
	}
	var reported []string
	if len(reports) > 0 {
		reported = reportedIn(newest(reports))
	}
	prs := openPRs(rec, repos, reported)
	var out []end
	named := namedBy(reports, prs)
	rest := slices.Clone(named)
	for i := range prs {
		part, had, perr := p.namedOf(ctx, t, prs, i, named)
		if perr != nil {
			return nil, perr
		}
		if len(part)+len(had) == 0 {
			continue
		}
		rest = slices.DeleteFunc(rest, func(sha string) bool { return slices.Contains(part, sha) || slices.Contains(had, sha) })
		tops, terr := p.top(ctx, t, prs[i].Repo, slices.Concat(part, had))
		if terr != nil {
			return nil, terr
		}
		tops = slices.DeleteFunc(tops, func(sha string) bool { return slices.Contains(had, sha) })
		out = append(out, end{pr: prs[i].Number, shas: append(tops, prs[i].HeadSHA)})
	}
	var others []string
	for _, sha := range rest {
		over, oerr := p.pushedOver(ctx, t.TenantID, sha, rec, repos)
		if oerr != nil {
			return nil, oerr
		}
		if over == "" { // else nobody has to read it, see handedOver
			others = append(others, sha)
		}
	}
	if len(others) > 0 {
		return append(out, end{shas: others}), nil
	}
	if len(out) == 0 { // it names nothing that is still there
		for i := range prs {
			out = append(out, end{pr: prs[i].Number, shas: []string{prs[i].HeadSHA}})
		}
	}
	return out, nil
}

// openPRs leaves out what openHeads does.
func openPRs(rec *deliverymodel.Delivery, repos, reported []string) []pull {
	var out []pull
	for i := range rec.PRs {
		pr := &rec.PRs[i]
		if pr.State != deliverymodel.PROpen || pr.HeadSHA == "" || !slices.Contains(repos, strings.ToLower(pr.Repo)) || !ofTask(rec, pr.HeadSHA, reported) {
			continue
		}
		o := pull{PR: pr, old: pr.OldHeads}
		if !pr.Fork && pr.Branch == taskkey.Branch(rec.TaskKey) { // also what its branch had before there was a pull request
			o.old = oldHeads(rec, pr.Repo)
		}
		out = append(out, o)
	}
	return out
}

// namedBy are the commits that the newest report names. First digits stand for each end of
// a pull request that begins with them.
func namedBy(reports []*taskmodel.Comment, prs []pull) []string {
	if len(reports) == 0 || newest(reports).Report == nil {
		return nil
	}
	var named []string
	add := func(sha string) {
		if !slices.Contains(named, sha) {
			named = append(named, sha)
		}
	}
	for _, c := range newest(reports).Report.Commits {
		sha := strings.ToLower(c.SHA)
		known := false
		for i := range prs {
			for _, at := range append(slices.Clone(prs[i].old), prs[i].HeadSHA) {
				if !gitsha.Full(sha) && SameCommit(at, sha) {
					add(at)
					known = true
				}
			}
		}
		if !known {
			add(sha)
		}
	}
	return named
}

// namedOf splits the named commits that pull request i was handed over by: part are still in
// it, had were replaced by a forced push, and a review of those says nothing about it now. A
// commit that a pull request ends or ended with belongs to that one, and not to another
// that was made on it.
func (p *Planner) namedOf(ctx context.Context, t *taskmodel.Task, prs []pull, i int, named []string) (part, had []string, err error) {
	pr := &prs[i]
	for _, sha := range named {
		if !gitsha.Full(sha) { // GitHub is asked only for full ids
			continue
		}
		own := pr.endedWith(sha)
		if !own && slices.ContainsFunc(prs, func(o pull) bool { return o.endedWith(sha) }) {
			continue
		}
		if !own { // what is on the default branch is no part of the pull request
			there, derr := p.contains(ctx, t, pr.Repo, "", sha)
			if derr != nil {
				return nil, nil, derr
			}
			if there {
				continue
			}
		}
		in, cerr := p.contains(ctx, t, pr.Repo, pr.HeadSHA, sha)
		if cerr != nil {
			return nil, nil, cerr
		}
		was := own
		for j := 0; j < len(pr.old) && !in && !was; j++ {
			if was, cerr = p.contains(ctx, t, pr.Repo, pr.old[j], sha); cerr != nil {
				return nil, nil, cerr
			}
		}
		if !in && !was {
			continue
		}
		if in {
			part = append(part, sha)
		} else {
			had = append(had, sha)
		}
	}
	return part, had, nil
}

// top leaves out the commits that another one of them was made on: a review of such a one
// did not read all of the pull request that was handed over.
func (p *Planner) top(ctx context.Context, t *taskmodel.Task, repo string, shas []string) ([]string, error) {
	var out []string
	for i, sha := range shas {
		below := false
		for j := 0; j < len(shas) && !below; j++ {
			if i == j {
				continue
			}
			var err error
			if below, err = p.contains(ctx, t, repo, shas[j], sha); err != nil {
				return nil, err
			}
		}
		if !below {
			out = append(out, sha)
		}
	}
	return out, nil
}
