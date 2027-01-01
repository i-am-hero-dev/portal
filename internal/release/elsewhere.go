package release

import (
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// refusedCommit is a commit whose newest verdict sent it back.
type refusedCommit struct {
	repo string
	back *Verdict
	// known reports whether a commit is in repo, as far as GitHub told.
	known func(sha string) bool
	// confirmed are the project's confirmed repos, lower case. The link of a report is
	// only the word of its author, so a commit in any other repo answers nothing.
	confirmed []string
}

// okElsewhere finds the ok that answers a back although it names a commit of another
// repo: what the back asked for was fixed there, so the refused commit itself never
// gets another review. That is so when
//   - the newest verdict of the task is an ok that counts, given after the back;
//   - every new commit handed over since the back is, by its link, in another confirmed
//     repo of the project;
//   - in each of these repos the last hand-over that brought new commits has its ok.
//
// Whether the task has newer work in the repo of the back is for the caller to see:
// this ok says nothing about it. verdicts and handOvers are those of one task.
func okElsewhere(c refusedCommit, verdicts []Verdict, handOvers []*taskmodel.Comment) *Verdict {
	newest := newestCounting(verdicts)
	if newest == nil || !newest.OK || c.back.SHA == "" || !newest.At.After(c.back.At) {
		return nil
	}
	fixes, ok := c.fixes(handOvers)
	if !ok || len(fixes) == 0 {
		return nil
	}
	for _, fix := range fixes {
		if !fix.accepted(verdicts) {
			return nil
		}
	}
	return newest
}

// laterFix is what the last hand-over with new commits in one repo brought there.
type laterFix struct {
	at   time.Time
	shas []string
}

// fixes are the last fixes by repo. A commit that an earlier report named, or the same
// one before, is not new. false: some new commit is not in another confirmed repo.
func (c *refusedCommit) fixes(handOvers []*taskmodel.Comment) (map[string]*laterFix, bool) {
	handOvers = slices.Clone(handOvers)
	slices.SortStableFunc(handOvers, func(a, b *taskmodel.Comment) int { return a.CreatedAt.Compare(b.CreatedAt) })
	seen, out := []string{strings.ToLower(c.back.SHA)}, map[string]*laterFix{}
	for _, h := range handOvers {
		if h.Report == nil {
			continue
		}
		brought := map[string]*laterFix{}
		for i := range h.Report.Commits {
			commit := &h.Report.Commits[i]
			sha := strings.ToLower(commit.SHA)
			if slices.ContainsFunc(seen, func(s string) bool { return sameCommit(s, sha) }) {
				continue
			}
			seen = append(seen, sha)
			if !h.CreatedAt.After(c.back.At) {
				continue
			}
			repo := repoOfLink(commit)
			if strings.EqualFold(repo, c.repo) || !slices.Contains(c.confirmed, repo) || c.known(sha) {
				return nil, false
			}
			if brought[repo] == nil {
				brought[repo] = &laterFix{at: h.CreatedAt}
			}
			brought[repo].shas = append(brought[repo].shas, sha)
		}
		maps.Copy(out, brought)
	}
	return out, true
}

// accepted: the newest verdict that counts about the commits of the fix is an ok given
// after the hand-over.
func (x *laterFix) accepted(verdicts []Verdict) bool {
	about := slices.DeleteFunc(slices.Clone(verdicts), func(v Verdict) bool { //nolint:gocritic // a few verdicts
		return v.SHA == "" || !slices.ContainsFunc(x.shas, func(sha string) bool { return sameCommit(sha, strings.ToLower(v.SHA)) })
	})
	v := newestCounting(about)
	return v != nil && v.OK && v.At.After(x.at)
}

// newestCounting is the newest verdict without the oks that do not count.
func newestCounting(verdicts []Verdict) *Verdict {
	var newest *Verdict
	for i := range verdicts {
		if v := &verdicts[i]; !v.Void() && (newest == nil || !v.At.Before(newest.At)) {
			newest = v
		}
	}
	return newest
}

// repoOfLink is owner/name, lower case, of the GitHub link of a reported commit, "" when it has
// none or the link is about something else.
func repoOfLink(c *taskmodel.CommitRef) string {
	u, err := url.Parse(c.URL)
	if err != nil || !strings.EqualFold(u.Host, "github.com") {
		return ""
	}
	p := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(p) != 4 || p[2] != "commit" || !sameCommit(strings.ToLower(p[3]), c.SHA) {
		return ""
	}
	return strings.ToLower(p[0] + "/" + p[1])
}

// AsksElsewhere: a last commit has no ok, and the newest verdict is one: it may answer
// the refusal of that commit from another repo.
func (f *CloseFacts) AsksElsewhere() bool {
	newest := newestCounting(f.Verdicts)
	return newest != nil && newest.OK && slices.ContainsFunc(f.lastCommits(), func(c lastCommit) bool { return f.okOf(c) == nil })
}

// toldIn: GitHub told about the commit in this repo.
func (f *CloseFacts) toldIn(repo, sha string) bool {
	return slices.ContainsFunc(f.Delivery.Commits, func(c deliverymodel.Commit) bool { return c.Repo == repo && sameCommit(c.SHA, sha) }) ||
		slices.ContainsFunc(f.Delivery.PRs, func(pr deliverymodel.PR) bool {
			return pr.Repo == repo && (sameCommit(pr.HeadSHA, sha) || sameCommit(pr.MergeSHA, sha))
		})
}

// AskedElsewhere are the tasks whose hand-overs AnswerElsewhere needs: a commit of the
// line was sent back, the newest verdict is an ok, and an ok after the back is on a
// commit that is not there. They need not be the same ok: the newest may name none.
func (f *Facts) AskedElsewhere() []string {
	newest := map[string]*Verdict{}
	for i := range f.Verdicts {
		if v := &f.Verdicts[i]; !v.CommitOnly && !v.Void() && (newest[v.TaskKey] == nil || !v.At.Before(newest[v.TaskKey].At)) {
			newest[v.TaskKey] = v
		}
	}
	var out []string
	for i := range f.Verdicts {
		back := &f.Verdicts[i]
		if back.OK || back.CommitOnly || !newest[back.TaskKey].OK || slices.Contains(out, back.TaskKey) || f.refusedAt(back) < 0 {
			continue
		}
		if slices.ContainsFunc(f.Verdicts, func(v Verdict) bool { //nolint:gocritic // a few verdicts
			return v.TaskKey == back.TaskKey && v.OK && !v.CommitOnly && !v.Void() && v.SHA != "" && v.At.After(back.At) && f.Line.Find(v.SHA) < 0
		}) {
			out = append(out, back.TaskKey)
		}
	}
	return out
}

// AnswerElsewhere adds to the verdicts of the task an ok on each refused commit of the
// line that an ok in another repo answers, unless newer work of the task is on the line. confirmed are the project's repos.
func (f *Facts) AnswerElsewhere(taskKey string, handOvers []*taskmodel.Comment, confirmed []string) {
	verdicts := f.verdictsOf(taskKey)
	known := func(sha string) bool { return f.Line.Find(sha) >= 0 }
	for i := range verdicts {
		back := &verdicts[i]
		if back.OK {
			continue
		}
		at := f.refusedAt(back)
		if at < 0 || f.worksAfter(taskKey, at) {
			continue
		}
		if ok := okElsewhere(refusedCommit{repo: f.Line.Repo, back: back, known: known, confirmed: confirmed}, verdicts, handOvers); ok != nil {
			answer := *ok
			answer.SHA = back.SHA
			f.Verdicts = append(f.Verdicts, answer)
		}
	}
}

// verdictsOf leaves out those that say nothing about the task.
func (f *Facts) verdictsOf(taskKey string) []Verdict {
	var out []Verdict
	for i := range f.Verdicts {
		if v := &f.Verdicts[i]; v.TaskKey == taskKey && !v.CommitOnly {
			out = append(out, f.Verdicts[i])
		}
	}
	return out
}

// refusedAt is the position of the commit that a verdict names, or of the merge of
// the pull request that ended with it, -1 when neither is on the line.
func (f *Facts) refusedAt(v *Verdict) int {
	if v.SHA == "" {
		return -1
	}
	for _, m := range f.Merges {
		if m.TaskKey == v.TaskKey && sameCommit(strings.ToLower(m.Head), v.SHA) {
			return f.Line.Find(m.SHA)
		}
	}
	return f.Line.Find(v.SHA)
}

// worksAfter: the task has a commit with code on the line after position at.
func (f *Facts) worksAfter(taskKey string, at int) bool {
	for i := at + 1; i < len(f.Line.Commits); i++ {
		if c := &f.Line.Commits[i]; !c.TextOnly && slices.Contains(c.Keys, taskKey) {
			return true
		}
	}
	return slices.ContainsFunc(f.Merges, func(m Merge) bool { return m.TaskKey == taskKey && f.Line.Find(m.SHA) > at })
}
