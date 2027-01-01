package reaction

import (
	"context"
	"fmt"
	"slices"
	"strings"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/taskkey"
)

// speaksFor: a review of a newer commit of the default branch, asked for after the
// back, reads sha too.
func (p *Pushed) speaksFor(ctx context.Context, tenantID, repo, sha string, rec *deliverymodel.Delivery, v *reviewed) (bool, error) {
	for i := range v.records {
		r := &v.records[i]
		if !r.takesSeat() || !strings.EqualFold(r.Repo, repo) || !r.CreatedAt.After(v.back) ||
			headOfPR(rec, r.SHA) {
			continue // the review of a pull request reads only what its branch adds
		}
		if in, err := p.Commits.Contains(ctx, tenantID, repo, r.SHA, sha); err != nil || in {
			return in, err
		}
	}
	return false, nil
}

// missingOnMain finds, for each repo, the newest pushed commit of the default branch
// that has no review and is still there, with the commits before it that no verdict
// was given on. Newest is the one that was pushed last: the times of commits can be
// in another order. None is missing when a newer commit was handed over since the
// back: that review speaks for it.
func (p *Pushed) missingOnMain(ctx context.Context, tenantID string, rec *deliverymodel.Delivery, pushes []Push, v *reviewed) ([]Fix, error) {
	var repos []string
	pushed := map[string][]string{}
	for _, x := range pushes {
		repo := strings.ToLower(x.Repo)
		if len(x.SHAs) > 0 && !slices.Contains(repos, repo) {
			repos = append(repos, repo)
		}
		pushed[repo] = append(pushed[repo], x.SHAs...)
	}
	var out []Fix
	for _, repo := range repos {
		line := ownOnMain(rec, repo)
		for _, sha := range slices.Backward(pushed[repo]) {
			if !slices.Contains(line, sha) {
				continue
			}
			if v.judged(sha) {
				break
			}
			if v.asked(sha) {
				if slices.ContainsFunc(v.records, func(r Record) bool { return r.CreatedAt.After(v.back) && r.names(sha) }) {
					break
				}
				continue
			}
			there, err := p.Commits.Contains(ctx, tenantID, repo, "", sha)
			if err != nil {
				return nil, fmt.Errorf("look for %s on the default branch of %s: %w", sha, repo, err)
			}
			if !there {
				continue // a force push took it away
			}
			read, err := p.speaksFor(ctx, tenantID, repo, sha, rec, v)
			if err != nil {
				return nil, fmt.Errorf("look for %s in a newer commit: %w", sha, err)
			}
			if !read {
				commits, uerr := p.inFix(ctx, tenantID, repo, v.unread(line, pushed[repo], sha), sha)
				if uerr != nil {
					return nil, uerr
				}
				out = append(out, Fix{Repo: repo, SHA: sha, Commits: commits})
			}
			break
		}
	}
	return out, nil
}

// ownOnMain lists the commits of the default branch of repo that are work of the task.
func ownOnMain(rec *deliverymodel.Delivery, repo string) []string {
	project := rec.TaskKey[:max(0, strings.LastIndex(rec.TaskKey, "-"))]
	var line []string
	for i := range rec.Commits {
		c := &rec.Commits[i]
		named := taskkey.Find(c.Title, project)
		if c.OnDefault && strings.EqualFold(c.Repo, repo) && (len(named) == 0 || slices.Contains(named, rec.TaskKey)) {
			line = append(line, c.SHA)
		}
	}
	return line
}

// inFix keeps those of the commits that sha was made on, and adds sha as the last.
// Newer work can be in the record before its push is told of, and is no part of it: it
// takes no place among the maxFixes newest that stay.
func (p *Pushed) inFix(ctx context.Context, tenantID, repo string, commits []string, sha string) ([]string, error) {
	out := []string{sha}
	for _, c := range slices.Backward(commits) {
		if len(out) == maxFixes {
			break
		}
		in, err := p.Commits.Contains(ctx, tenantID, repo, sha, c)
		if err != nil {
			return nil, fmt.Errorf("look for %s in %s: %w", c, sha, err)
		}
		if in {
			out = append(out, c)
		}
	}
	slices.Reverse(out)
	return out, nil
}

// unread lists the commits beside sha that nobody has read yet: what was pushed
// before it, and what the record has after the last commit with a verdict.
func (v *reviewed) unread(line, pushed []string, sha string) []string {
	from := len(line)
	for i, c := range line {
		if v.judged(c) {
			from = i + 1
		}
	}
	var out []string
	for i, c := range line {
		before := slices.Contains(pushed, c) && slices.Index(pushed, c) < slices.Index(pushed, sha)
		if c != sha && !v.judged(c) && (before || (i >= from && !slices.Contains(pushed, c))) {
			out = append(out, c)
		}
	}
	return out
}

// missingHeads lists the last commits of the pushed own open pull requests that have no
// review. Another one of the task, which was there before the back, answers nothing.
// wait is why one cannot be looked at yet, see settling.
func (p *Pushed) missingHeads(ctx context.Context, tenantID string, rec *deliverymodel.Delivery, pushes []Push, seen *reviewed) (missing []Fix, wait *Step, err error) {
	for _, pr := range rec.OwnPRs() {
		if !ofPush(pushes, pr) {
			continue
		}
		if w, werr := p.settling(ctx, tenantID, rec, pr); werr != nil {
			return nil, nil, werr
		} else if w != nil {
			wait = w
			continue
		}
		if !unfinished(rec, pr.HeadSHA) && !seen.asked(pr.HeadSHA) {
			missing = append(missing, Fix{Repo: strings.ToLower(pr.Repo), SHA: pr.HeadSHA, PR: pr.Number, Commits: []string{pr.HeadSHA}})
		}
	}
	return missing, wait, nil
}

func headOfPR(rec *deliverymodel.Delivery, sha string) bool {
	return slices.ContainsFunc(rec.PRs, func(pr deliverymodel.PR) bool { return pr.HeadSHA == sha })
}
