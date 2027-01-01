package release

import (
	"slices"
	"strings"
	"time"

	deliverymodel "iamhero.dev/internal/delivery/model"
	releasemodel "iamhero.dev/internal/release/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// CloseFacts is what the closing rule looks at.
type CloseFacts struct {
	Task *taskmodel.Task
	// Delivery is what GitHub told about the task's commits; nil = nothing.
	Delivery *deliverymodel.Delivery
	// HandOver is the newest report that handed the task over and named commits,
	// else the newest that named none; nil = no hand-over.
	HandOver *taskmodel.Comment
	// HandOvers are all of them, Repos the project's confirmed repos, lower case.
	// Both are needed only when AsksElsewhere.
	HandOvers []*taskmodel.Comment
	Repos     []string
	Verdicts  []Verdict
	// Covering (verdicts of other tasks) and Lines are needed only when AsksOthers.
	Covering []Verdict
	Lines    []taskmodel.Line
	// Line is the project's main as it was last read; needed only when AsksLine.
	Line *releasemodel.Line
	// Checked are the ids of the scenarios that other tasks check, see AsksCheckTask.
	Checked []string
	// Deployed are the repos that came to production at least once. The merges of any
	// other repo, such as a library, are not waited for: no marker would ever name them.
	Deployed []string
}

// NotClosable says why an agent may not close the task, all reasons at once;
// empty = it may. The rule: the task is in review, its last commit has an ok
// verdict, none of its pull requests is open, no question waits for the owner, its merges are on
// production, and every production or manual scenario is answered with a pass. What iamhero checks on
// production has to pass after the merged pull requests came there. A manual scenario
// without an answer is left to the task that checks it, when there is one.
func NotClosable(f *CloseFacts) []string {
	var why []string
	if f.Task.WorkStatus() != taskmodel.StatusReview {
		why = append(why, "it is not in review")
	}
	if reason := f.reviewMissing(); reason != "" {
		if f.voidOK() {
			reason += " (" + unknownReviewer(f.Task.Key) + ")"
		}
		why = append(why, reason)
	}
	if f.Delivery != nil {
		for _, p := range f.Delivery.OpenPRs() {
			why = append(why, "pull request "+(&taskmodel.PullRef{Repo: p.Repo, Number: p.Number}).String()+" is not merged")
		}
	}
	if len(f.Task.BlockingQuestions()) > 0 {
		why = append(why, "a question to the owner is open")
	}
	why = append(why, f.scenariosMissing()...)
	if names := f.notLive(); len(names) > 0 {
		why = append(why, strings.Join(names, ", ")+" "+notLiveYet)
	}
	return why
}

// voidOK: the newest verdict is an ok that does not count.
func (f *CloseFacts) voidOK() bool {
	var newest *Verdict
	for i := range f.Verdicts {
		if v := &f.Verdicts[i]; newest == nil || !v.At.Before(newest.At) {
			newest = v
		}
	}
	return newest != nil && newest.Void()
}

func (f *CloseFacts) reviewMissing() string {
	newest := newestCounting(f.Verdicts)
	switch {
	case newest == nil:
		return "nobody reviewed it"
	case !newest.OK:
		return "the newest review sent it back"
	}
	commits, reported := f.lastCommits(), f.reportedElsewhere()
	for _, c := range commits {
		if f.accepted(c) == nil {
			return "the last commit " + c.sha[:min(8, len(c.sha))] + " has no ok review"
		}
	}
	const again = "it was handed over again after the newest ok review"
	moved := f.movedToReview()
	since := moved
	if f.HandOver != nil && f.HandOver.CreatedAt.After(since) {
		since = f.HandOver.CreatedAt
	}
	switch {
	case len(reported) > 0:
		if !slices.ContainsFunc(reported, func(c lastCommit) bool { return f.acceptedSince(c, since) }) {

			return "no ok review since the last hand-over names a commit of it that GitHub did not tell about: " + shortSHAs(reported)
		}
	case len(commits) == 0 && newest.At.Before(since) && !f.reviewedUnderSince(since):
		return again
	case newest.At.Before(moved) && !f.namedCommitsSince(newest.At):
		// It went to review after the ok, and no report since names a commit. A
		// report that only answers a scenario does not move the task.
		return again
	}
	return ""
}

func (f *CloseFacts) namedCommitsSince(at time.Time) bool {
	return f.handOverNamesCommits() && f.HandOver.CreatedAt.After(at)
}

func (f *CloseFacts) handOverNamesCommits() bool {
	return f.HandOver != nil && f.HandOver.Report != nil && len(f.HandOver.Report.Commits) > 0
}

// reportedElsewhere are the commits of the last hand-over that GitHub told
// nothing about: not pushed, or of a repo without the GitHub App. Which of them
// is the last one is not known.
func (f *CloseFacts) reportedElsewhere() []lastCommit {
	if !f.handOverNamesCommits() {
		return nil
	}
	var out []lastCommit
	for i := range f.HandOver.Report.Commits {
		if sha := strings.ToLower(f.HandOver.Report.Commits[i].SHA); !f.toldByGitHub(sha) && !f.covered(sha) {
			out = append(out, lastCommit{sha: sha})
		}
	}
	return out
}

func (f *CloseFacts) toldByGitHub(sha string) bool {
	d := f.Delivery
	return d != nil && (slices.ContainsFunc(d.Commits, func(c deliverymodel.Commit) bool { return sameCommit(c.SHA, sha) }) ||
		slices.ContainsFunc(d.PRs, func(pr deliverymodel.PR) bool { return sameCommit(pr.HeadSHA, sha) || sameCommit(pr.MergeSHA, sha) }))
}

// lastCommit is a commit that needs an ok. head is the last commit of the pull
// request that made it, whose ok counts as well.
type lastCommit struct{ sha, head, work, repo string }

// lastCommits are the last commit of each repo and the head of each open pull
// request. Last is the newest by its own time and the last one GitHub told: a
// commit made before a merge may be pushed after it.
func (f *CloseFacts) lastCommits() []lastCommit {
	d := f.Delivery
	if d == nil {
		return nil
	}
	newest, told := map[string]int{}, map[string]int{}
	for i := range d.Commits {
		c := &d.Commits[i]
		if f.foreign(c) {
			continue
		}
		if j, have := newest[c.Repo]; !have || !c.At.Before(d.Commits[j].At) {
			newest[c.Repo] = i
		}
		told[c.Repo] = i
	}
	var out []lastCommit
	for i := range d.Commits {
		if c := &d.Commits[i]; !f.foreign(c) && (newest[c.Repo] == i || told[c.Repo] == i) {
			head, work := f.headOf(c)
			out = append(out, lastCommit{sha: c.SHA, head: head, work: work, repo: c.Repo})
		}
	}
	for i := range d.PRs {
		if pr := &d.PRs[i]; pr.State == deliverymodel.PROpen && pr.HeadSHA != "" {
			out = append(out, lastCommit{sha: pr.HeadSHA, work: pr.Work})
		}
	}
	return out
}

// okOf is the newest verdict about the commit when it is ok, else nil. A refusal
// that names no commit is about every one; an ok that names none is about none. A
// refusal can be answered by an ok in another repo, see okElsewhere.
func (f *CloseFacts) okOf(c lastCommit) *Verdict {
	var newest *Verdict
	for i := range f.Verdicts {
		v := &f.Verdicts[i]
		about := sameCommit(c.sha, v.SHA) || sameCommit(c.head, v.SHA) || sameCommit(c.work, v.SHA) || (!v.OK && v.SHA == "" && v.Report.IsZero())
		if about && !v.Void() && (newest == nil || !v.At.Before(newest.At)) {
			newest = v
		}
	}
	if newest != nil && !newest.OK && c.repo != "" {
		return okElsewhere(refusedCommit{repo: c.repo, back: newest, known: func(sha string) bool { return f.toldIn(c.repo, sha) }, confirmed: f.Repos}, f.Verdicts, f.HandOvers)
	}
	if newest == nil || !newest.OK {
		return nil
	}
	return newest
}

// sameCommit compares two hashes, either of which may be written short.
func sameCommit(a, b string) bool {
	b = strings.ToLower(b)
	return a != "" && b != "" && (strings.HasPrefix(a, b) || strings.HasPrefix(b, a))
}

// scenariosMissing names the scenarios that keep the task open. What the owner
// said about one outranks its answer.
func (f *CloseFacts) scenariosMissing() []string {
	t := f.Task
	var stale []string
	if f.Delivery != nil {
		stale = t.UncheckedSince(f.Delivery.CheckedFrom())
	}
	answers := t.MachineAnswers(t.LastAnswers)
	var why []string
	for i := range t.Scenarios {
		sc := &t.Scenarios[i]
		verdict := t.VerdictOf(sc.ID)
		switch {
		case verdict != nil && verdict.Verdict == taskmodel.VerdictRejected:
			why = append(why, "the owner rejected scenario "+sc.ID)
		case verdict != nil || (sc.Tag != "prod" && sc.Tag != "manual"):
		case slices.Contains(stale, sc.ID):
			why = append(why, "scenario "+sc.ID+" (@prod) was not checked since the merge came to production (no check counts before the deploy marker has the merge; the owner may accept the scenario)")
		case !slices.ContainsFunc(answers, func(a taskmodel.ScenarioResult) bool { return a.ID == sc.ID && a.Result == "pass" }) && (!slices.Contains(f.Checked, sc.ID) || !unanswered(sc, answers)):
			why = append(why, f.noAnswer(sc, answers))
		}
	}
	return why
}
