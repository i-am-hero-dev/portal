package release

import (
	"slices"
	"strings"

	"iamhero.dev/internal/release/model"
)

// JudgeHead says what the reviews of a task keep from being merged: head is the
// full sha of the last commit of its open pull request. nil: the newest review
// that counts accepted exactly this commit. It is Judge for a line that has this
// one commit, so an ok counts here when it would count for a release, an ok on
// an earlier commit says nothing, and a "back" on the head stands until an ok of
// its reviewer answers it (StandingBack). Once the head
// has an ok, a "back" that names another commit is about other work, such as another
// pull request of the task, and does not hold this one.
// A head that no "back" names is not sent back: with only the back of an earlier commit it has
// no review yet.
//
// An ok that gives only the first digits of a commit is left out: another commit can
// begin with the same ones, and nobody may have read that. A "back" holds by them.
func JudgeHead(taskKey, head string, verdicts []Verdict) *Block {
	if block := StandingBack(taskKey, head, verdicts); block != nil {
		return block
	}
	return JudgeNewest(taskKey, head, verdicts)
}

// JudgeNewest is JudgeHead by the newest verdicts alone, for a caller that asked
// StandingBack of all of them and then leaves some out.
func JudgeNewest(taskKey, head string, verdicts []Verdict) *Block {
	names := func(v *Verdict) bool { return v.SHA != "" && strings.HasPrefix(head, strings.ToLower(v.SHA)) }
	short := func(v Verdict) bool { return v.OK && names(&v) && !v.AcceptsHead(head) && !v.Void() }              //nolint:gocritic // a few verdicts
	onlyShort := slices.ContainsFunc(verdicts, func(v Verdict) bool { return v.TaskKey == taskKey && short(v) }) //nolint:gocritic // the same
	verdicts = slices.DeleteFunc(slices.Clone(verdicts), short)
	if slices.ContainsFunc(verdicts, func(v Verdict) bool { return v.TaskKey == taskKey && v.AcceptsHead(head) }) { //nolint:gocritic // the same
		verdicts = slices.DeleteFunc(verdicts, func(v Verdict) bool { return !v.OK && v.SHA != "" && !names(&v) }) //nolint:gocritic // the same
	}
	line := &model.Line{Commits: []model.Commit{{SHA: head, Keys: []string{taskKey}}}}
	block := newReviews(&Facts{Line: line, Verdicts: verdicts}).block(0, 0)
	back := func(v Verdict) bool { return v.TaskKey == taskKey && !v.OK && names(&v) } //nolint:gocritic // the same
	if block != nil && block.Reason == ReasonBack && !slices.ContainsFunc(verdicts, back) {
		block = notReviewedSinceBack(taskKey, head, verdicts)
	}
	if block != nil && block.Reason == ReasonNoReview && onlyShort {
		block.Detail = "the ok of " + taskKey + " gives only the first digits of its commit: it needs a review of the full id"
	}
	return block
}

// AcceptsHead reports whether the verdict is an ok that counts on exactly the commit
// head, a full sha.
func (v *Verdict) AcceptsHead(head string) bool {
	return v.OK && !v.Void() && v.SHA != "" && strings.EqualFold(v.SHA, head)
}

// notReviewedSinceBack is why a head waits that no "back" names.
func notReviewedSinceBack(taskKey, head string, verdicts []Verdict) *Block {
	why := "no review of " + taskKey + " covers this commit yet: its last back is about another one"
	accepts := func(v Verdict) bool { return v.TaskKey == taskKey && v.OK && v.Void() }                              //nolint:gocritic // a few
	if slices.ContainsFunc(verdicts, func(v Verdict) bool { return accepts(v) && strings.EqualFold(v.SHA, head) }) { //nolint:gocritic // few
		why = unknownReviewer(taskKey)
	}
	return &Block{Reason: ReasonNoReview, Detail: why}
}
