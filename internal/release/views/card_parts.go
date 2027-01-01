package views

import (
	"cmp"
	"slices"
	"strconv"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
)

// The card shows firstMarks holds and approvals and folds the others, up to maxMarks.
const (
	firstMarks = 5
	maxMarks   = 50
)

// marks are the hold that keeps the rest, the other holds, then the approvals,
// each newest first.
func (v *CardView) marks() (first, rest []*model.Mark, unlisted int) {
	all := make([]*model.Mark, 0, len(v.Marks))
	for i := range v.Marks {
		all = append(all, &v.Marks[i])
	}
	slices.SortStableFunc(all, func(a, b *model.Mark) int {
		return cmp.Or(cmp.Compare(v.rank(a), v.rank(b)), b.At.Compare(a.At))
	})
	if len(all) <= firstMarks {
		return all, nil, 0
	}
	shown := min(len(all), maxMarks)
	return all[:firstMarks], all[firstMarks:shown], len(all) - shown
}

// approvalNote says what a hold or a later review did to the approval. "" when nothing
// did: the label says that it counts, and the same line under each would hide the others.
func (v *CardView) approvalNote(m *model.Mark) string {
	counts, why, _ := v.ApprovalCounts(m)
	if a := v.approval(m); counts && a.Back == nil && !a.NotShipped {
		return ""
	}
	return why
}

// lapsed: the commit has only approvals of agents, and later reviews cancelled them.
func (v *CardView) lapsed(sha string) bool {
	s := v.Standing(sha)
	return s != nil && s.Lapsed()
}

// approval is what became of the approval, nil for a hold.
func (v *CardView) approval(m *model.Mark) *release.Approval { return approvalOf(v.State, m) }

func approvalOf(st *release.State, m *model.Mark) *release.Approval {
	if s := st.Standing(m.SHA); s != nil {
		for i := range s.Approvals {
			if s.Approvals[i].ID == m.ID {
				return &s.Approvals[i]
			}
		}
	}
	return nil
}

// markChip is the label of the mark in the list.
func (v *CardView) markChip(m *model.Mark) string {
	if a := v.approval(m); a != nil && a.Lapsed() {
		return approvalLapsed
	}
	return markLabel(m.Kind)
}

const approvalLapsed = "APPROVAL LAPSED"

// clearQuestion is the question before the mark ends. That an approval does not
// count for its own commit does not say that nothing hangs on it, so it names what does.
func clearQuestion(st *release.State, m *model.Mark) string {
	if a := approvalOf(st, m); a != nil && a.Lapsed() {
		q := "Withdraw the approval of " + short(m.SHA) + "? A later review cancelled it for this commit."
		if a.Accepted {
			q += " It may ship on the later ok."
		}
		if a.Answered {
			q += " A release that also has the later ok may still need it."
		}
		if a.Earlier {
			q += losesEarlier(m)
		}
		if anotherStays(m, st.Marks) {
			q += " Another approval of this commit stays."
		}
		return q
	}
	return clearInForce(m, st.Marks)
}

func (v *CardView) rank(m *model.Mark) int {
	b := v.Answer.Blocked
	switch {
	case m.Kind != model.KindHold:
		return 2
	case b != nil && b.Commit != nil && b.Commit.SHA == m.SHA:
		return 0
	}
	return 1
}

// next is what the owner can do about a block.
func (v *CardView) next(b *release.Block) string {
	switch b.Reason {
	case release.ReasonHold:
		return "Clear the hold below when its reason is gone."
	case release.ReasonNoTask:
		if c := b.Commit; c != nil && !c.FilesRead && !c.MergeRead {
			return "It is looked at again within the hour, and after the next push."
		}
		return "It needs an ok review of a Codex session made on this commit. If none can be had, approve it below."
	case release.ReasonNoReview:
		return "It needs an ok review made on this commit or a later one, or your approval below."
	case release.ReasonBack:
		if b.Alone {
			return "Or approve it below."
		}
		return "Fix it and get a new ok review. Or ship it as it is: on the page of its task, press Approve at the newest sent-back commit of the task itself. That covers the earlier ones it is built on; one on another branch needs its own."
	case release.ReasonNotGreen:
		if len(v.Line.Checks) == 0 {
			return "Set the required checks below."
		}
		if v.fromPulls() && b.Commit != nil && b.Commit.ChecksOf != "" {
			return "Wait for the check, or run it again on the last commit of its pull request, or on this commit itself. The commits after it wait too."
		}
		if v.fromPulls() {
			return "No pull request made it, so it needs a run of the checks on itself. The commits after it wait too."
		}
		return "Wait for the check, or fix it and run it again on GitHub. A newer green commit will do too."
	case release.ReasonProduction:
		switch l := v.Line; {
		case l.Production == "":
			return ""
		case l.Base != l.Production && l.Problem != "":
			return "It is tried again within the hour, and after the next push."
		case l.Base != l.Production:
			return "This takes a few seconds."
		case l.OffBranch:
			return "Deploy a commit of that branch, then this is read again."
		}
		return "Check them by hand and deploy a newer commit; the deploy marker then starts the count again."
	}
	return ""
}

// linkID names a link of the card: the commit's own (part 0) or a task in its title.
func linkID(place string, c *model.Commit, part int) string {
	return "release-" + place + "-" + short(c.SHA) + "-" + strconv.Itoa(part)
}
