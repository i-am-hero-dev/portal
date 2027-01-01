// Package views renders the release card of the project page.
package views

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
)

// maxCommits is how many of the newest commits the card lists and offers in the
// form; agents reach the older ones with the MCP tools.
const maxCommits = 50

var keyInTitle = regexp.MustCompile(`[A-Z][A-Z0-9]*-[0-9]+`)

// part is a piece of a commit's title; key marks the ones that are a task.
type part struct {
	text string
	key  bool
}

// titleParts cuts the title at the tasks it names. Tasks that only the rest of
// the message names come after it.
func titleParts(c *model.Commit) []part {
	var out []part
	at, named := 0, map[string]bool{}
	for _, m := range keyInTitle.FindAllStringIndex(c.Title, -1) {
		key := c.Title[m[0]:m[1]]
		if !slices.Contains(c.Keys, key) {
			continue
		}
		out = append(out, part{text: c.Title[at:m[0]]}, part{text: key, key: true})
		at, named[key] = m[1], true
	}
	out = append(out, part{text: c.Title[at:]})
	for _, k := range c.Keys {
		if !named[k] {
			out = append(out, part{text: " "}, part{text: k, key: true})
		}
	}
	return out
}

// CardView is the release card.
type CardView struct {
	ProjectID string
	// Said is what a change did, for a screen reader; "" when nothing changed.
	Said string
	*release.State
}

func (v *CardView) url() string { return "/projects/" + v.ProjectID + "/release" }

// triggers: a verdict moves the card through gtd-changed, the waiter's read of
// the branch and the marks through release-changed.
func (v *CardView) triggers() string {
	return "fresh-refresh, release-changed-" + v.ProjectID + " from:body, release-changed from:body, gtd-changed from:body delay:2s, poll-offline-5m from:body"
}

// status is the chip in the header.
func (v *CardView) status() (text, class string) {
	a := &v.Answer
	switch {
	case a.Candidate != nil:
		return "READY", "t-s-green"
	case a.UpToDate:
		return "UP TO DATE", "t-s-out"
	case a.Blocked != nil && a.Blocked.Reason == release.ReasonHold:
		return "ON HOLD", "t-s-amber"
	case a.Blocked != nil && a.Blocked.Reason == release.ReasonProduction:
		return "NOT KNOWN", "t-s-amber"
	}
	return "NOTHING TO SHIP", "t-s-amber"
}

// commits are the listed ones, newest first.
func (v *CardView) commits() []*model.Commit {
	var out []*model.Commit
	for i := len(v.Line.Commits) - 1; i >= 0 && len(out) < maxCommits; i-- {
		out = append(out, &v.Line.Commits[i])
	}
	return out
}

// options are the commits the form offers: the listed ones and the one that holds
// the rest, however old it is.
func (v *CardView) options() []*model.Commit {
	out := v.commits()
	if b := v.Answer.Blocked; b != nil && b.Commit != nil && !slices.ContainsFunc(out, v.preselect) {
		out = append(out, b.Commit)
	}
	return out
}

func (v *CardView) older() int { return len(v.Line.Commits) - maxCommits }

// marked reports whether c has an open mark of this kind.
func (v *CardView) marked(c *model.Commit, kind string) bool {
	return slices.ContainsFunc(v.Marks, func(m model.Mark) bool { return m.Kind == kind && m.SHA == c.SHA })
}

func (v *CardView) isCandidate(c *model.Commit) bool {
	return v.Answer.Candidate != nil && v.Answer.Candidate.SHA == c.SHA
}

// preselect is the commit the form starts with: the one that holds the rest.
func (v *CardView) preselect(c *model.Commit) bool {
	b := v.Answer.Blocked
	return b != nil && b.Commit != nil && b.Commit.SHA == c.SHA
}

func (v *CardView) branch() string {
	return cmp.Or(v.Line.Branch, "the default branch")
}

func (v *CardView) after() string {
	branch := v.branch()
	if v.Line.Total == 1 {
		return "1 commit after it on " + branch
	}
	return strconv.Itoa(v.Line.Total) + " commits after it on " + branch
}

// unknown: nothing can be said, so no commit is to blame.
func (v *CardView) unknown() bool {
	return v.Answer.Blocked != nil && v.Answer.Blocked.Reason == release.ReasonProduction
}

// staleProblem: the last read failed and the card shows an earlier one. When
// there is none to show, the answer itself says the problem.
func (v *CardView) staleProblem() bool {
	return v.Line.Problem != "" && v.Line.Base == v.Line.Production && !v.Line.ReadAt.IsZero()
}

// clearInForce asks before a mark that counts ends. marks are all that are in force.
// The approval of an orchestrator run ends with the one that a person withdraws.
func clearInForce(m *model.Mark, marks []model.Mark) string {
	if m.Kind == model.KindHold {
		return "Clear the hold on " + short(m.SHA) + "? The commit may then ship."
	}
	q := "Withdraw the approval of " + short(m.SHA) + "?"
	if anotherStays(m, marks) {
		q += " Another approval of this commit stays."
	} else {
		q += " It then needs a review again."
	}
	return q + losesEarlier(m)
}

func anotherStays(m *model.Mark, marks []model.Mark) bool {
	return slices.ContainsFunc(marks, func(o model.Mark) bool { return o.ID != m.ID && o.Kind == m.Kind && o.SHA == m.SHA && !o.RunGate })
}

// losesEarlier names what else an approval on the page of a task is about.
func losesEarlier(m *model.Mark) string {
	if m.TaskKey == "" {
		return ""
	}
	return " The earlier commits of " + m.TaskKey + " that it is built on lose it too."
}

// fromPulls: the checks of a merged pull request count for its commit.
func (v *CardView) fromPulls() bool { return v.Line.ChecksFrom == model.ChecksFromPull }

func (v *CardView) checks() string { return strings.Join(v.Line.Checks, "\n") }

func reasonChip(r release.Reason) string {
	switch r {
	case release.ReasonHold:
		return "HOLD"
	case release.ReasonBack:
		return "SENT BACK"
	case release.ReasonNoTask:
		return "NO TASK"
	case release.ReasonNoReview:
		return "NOT REVIEWED"
	case release.ReasonNotGreen:
		return "CHECKS"
	}
	return "WAITING"
}

// lastDeploy is how the last deploy ended. One whose check failed has no deploy
// step: the check stands for it.
func (v *CardView) lastDeploy() *model.Step {
	if c := v.DeployCheck; c != nil && c.Failed && (v.Deploy == nil || v.Deploy.At.Before(c.At)) {
		return c
	}
	return v.Deploy
}

// waitsForDeploy: the last tag has led to no result yet, and what stands under
// "deploy" is about an earlier commit. Once production has the commit, by hand or
// with a later one, nobody waits any more.
func (v *CardView) waitsForDeploy() bool {
	t, d := v.Tag, v.lastDeploy()
	return slices.Contains(v.Line.SHAs(), t.SHA) && (d == nil || d.At.Before(t.At))
}

func deployChip(r *model.Step) string {
	if r.Failed {
		return "FAILED"
	}
	return "RELEASED"
}

func markLabel(kind string) string {
	if kind == model.KindHold {
		return "HOLD"
	}
	return "APPROVED"
}

func markBy(m *model.Mark) string {
	who := m.ByName
	if who == "" {
		who = "you"
	}
	return fmt.Sprintf("%s · %s", who, clock(m.At))
}

func short(sha string) string { return sha[:min(8, len(sha))] }

func option(c *model.Commit) string {
	r := []rune(c.Title)
	if len(r) > 80 {
		r = append(r[:79], '…')
	}
	return c.ShortSHA() + " " + string(r)
}

func clock(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") }

// notInDeploy is the chip of a commit of which the deploy ships nothing.
func notInDeploy(c *model.Commit) string {
	return "NOT IN THIS DEPLOY: " + strings.ToUpper(c.NotInDeploy) + " ONLY"
}
