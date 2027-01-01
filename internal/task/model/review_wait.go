// Package model: review_wait.go says what a task in review with an ok
// verdict still waits for, so a list can tell it from a task nobody reviewed.
package model

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// ReviewWait is what holds back a task whose newest verdict is ok. At least
// one of the fields is set.
type ReviewWait struct {
	// Tasks are the keys of the open tasks it depends on.
	Tasks []string
	// Pulls name its pull requests that are not merged: "#12 of acme/app".
	Pulls []string
	// Owner: a question waits for the owner's answer.
	Owner bool
	// Production: a @prod scenario has not passed on production yet.
	Production bool
}

// maxWaitTasks is how many task keys the text names; the rest are counted.
const maxWaitTasks = 2

// WaitPart is one piece of the text: Key is set when it names a task (a page
// makes it a link), Text otherwise. Before is what separates it from the
// piece in front of it.
type WaitPart struct{ Before, Key, Text string }

// Parts are the pieces after "ok, waits for", in reading order.
func (w *ReviewWait) Parts() []WaitPart {
	var parts []WaitPart
	for i, key := range w.Tasks {
		if i == maxWaitTasks {
			parts = append(parts, WaitPart{Text: fmt.Sprintf("%d more", len(w.Tasks)-maxWaitTasks)})
			break
		}
		parts = append(parts, WaitPart{Key: key})
	}
	for i, name := range w.Pulls {
		if i == maxWaitTasks {
			more := fmt.Sprintf("%d more pull request", len(w.Pulls)-maxWaitTasks)
			if len(w.Pulls) > maxWaitTasks+1 {
				more += "s"
			}
			parts = append(parts, WaitPart{Text: more})
			break
		}
		parts = append(parts, WaitPart{Text: "the merge of " + name})
	}
	if w.Owner {
		parts = append(parts, WaitPart{Text: "you"})
	}
	if w.Production {
		parts = append(parts, WaitPart{Text: "a production check"})
	}
	for i := 1; i < len(parts); i++ {
		parts[i].Before = ", "
		if i == len(parts)-1 {
			parts[i].Before = " and "
		}
	}
	return parts
}

// WaitLead starts the text of every ReviewWait.
const WaitLead = "ok, waits for "

// Text is the whole reason in words: "ok, waits for DEMO-12 and you".
func (w *ReviewWait) Text() string {
	var b strings.Builder
	b.WriteString(WaitLead)
	for _, p := range w.Parts() {
		b.WriteString(p.Before + p.Key + p.Text)
	}
	return b.String()
}

// NewReviewWait is what the task waits for besides its verdict, nil when
// nothing. open are the keys of the tasks it depends on that are not closed,
// pulls the names of its pull requests that are not merged.
func NewReviewWait(t *Task, open, pulls []string) *ReviewWait {
	w := &ReviewWait{Tasks: open, Pulls: pulls, Production: t.NeedsProdCheck()}
	for i := range t.Questions {
		if q := &t.Questions[i]; t.ownerTurn(q) && !q.IsSplitProposal() {
			w.Owner = true
		}
	}
	if len(w.Tasks)+len(w.Pulls) == 0 && !w.Owner && !w.Production {
		return nil
	}
	return w
}

// NeedsProdCheck: a @prod scenario has neither a passing machine check of its
// present text nor the owner's yes.
func (t *Task) NeedsProdCheck() bool {
	for i := range t.Scenarios {
		sc := &t.Scenarios[i]
		if sc.Tag != "prod" || acceptedIn(t.Verdicts, sc.ID) {
			continue
		}
		if c := t.ProdCheckOf(sc.ID); c == nil || !c.Pass {
			return true
		}
	}
	return false
}

// LastVerdict is the newest verdict that counts, nil without one, and the commit
// it is about: the one it names, else the last one reported before it.
// unreviewed: the work was handed over again since, so the verdict is not about
// what there is now. comments are oldest first.
func LastVerdict(comments []*Comment) (last *Comment, sha string, unreviewed bool) {
	var newest newestVerdicts
	reported, known := "", make([]string, 0, len(comments))
	for _, c := range inOrder(comments) {
		switch {
		case c.Review != nil && !newest.add(c):
		case c.Review != nil:
			last, sha, unreviewed = c, cmp.Or(c.Review.SHA, c.Review.TakesBack, reported), false
			if c.Review.ofReport() {
				sha = ""
			}
			known = append(known, c.Review.SHA)
		case c.Report != nil:
			again := last != nil && last.Review.Verdict == ReviewBack && c.Report.State == ReportReadyForReview
			for i := range c.Report.Commits {
				reported = c.Report.Commits[i].SHA
				again = again || !hasCommit(known, reported)
				known = append(known, reported)
			}
			unreviewed = last != nil && (unreviewed || again)
		}
	}
	if last != nil && last.Review.Accepts() && !OKStands(comments) {
		unreviewed = true
	}
	return last, sha, unreviewed
}

// NewestCommitVerdict is the newest verdict that names a commit and counts, nil
// without one. A late verdict names no commit. comments are oldest first.
func NewestCommitVerdict(comments []*Comment) *Comment {
	for _, c := range slices.Backward(inOrder(comments)) {
		if c.Review != nil && c.Review.countsAtCommit() {
			return c
		}
	}
	return nil
}

// countsAtCommit: the verdict names its commit, and it is not an ok that counts
// for nothing.
func (r *Review) countsAtCommit() bool {
	return cmp.Or(r.SHA, r.TakesBack) != "" && (r.Verdict != ReviewOK || r.Accepts() && !r.NoSecondOpinion)
}

// OwnVerdict is the verdict about the commit sha itself that makes another review
// of it pointless, nil without one: the newest that counts, whatever was said about
// other commits since. For a Codex reviewer it is also an ok of a Codex session that
// is no second opinion, as the same model would only repeat it.
// codexNeeded: only the ok of Codex counts at this commit, so an ok of another
// model settles nothing. comments are oldest first.
func OwnVerdict(comments []*Comment, sha string, byCodex, codexNeeded bool) *Comment {
	if byCodex && codexNeeded {
		return OwnCodexVerdict(comments, sha, time.Time{})
	}
	for _, c := range slices.Backward(inOrder(comments)) {
		r := c.Review
		if r == nil || !hasCommit([]string{cmp.Or(r.SHA, r.TakesBack)}, sha) {
			continue
		}
		switch {
		case byCodex && !r.ReviewerUnknown && strings.Contains(c.AuthorID, "#codex-"):
			return c
		case r.countsAtCommit():
			return c
		}
	}
	return nil
}

// ReviewedCommit is the commit the newest accepting verdict is about: the one
// it names, else the last one reported before it. "" when neither names any.
// comments are oldest first.
func ReviewedCommit(comments []*Comment) string {
	reported, reviewed := "", ""
	for _, c := range inOrder(comments) {
		switch {
		case c.Review != nil && c.Review.Accepts() && !c.Review.ofReport():
			reviewed = cmp.Or(c.Review.SHA, reported)
		case c.Report != nil && len(c.Report.Commits) > 0:
			reported = c.Report.Commits[len(c.Report.Commits)-1].SHA
		}
	}
	return reviewed
}

// hasCommit compares by the shorter of two hashes: reports and reviews may
// give 7 to 40 digits of the same commit.
func hasCommit(shas []string, sha string) bool {
	return slices.ContainsFunc(shas, func(s string) bool {
		n := min(len(s), len(sha))
		return n > 0 && s[:n] == sha[:n]
	})
}
