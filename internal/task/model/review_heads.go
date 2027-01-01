package model

import "strings"

// OKStandsOn is OKStands for a task whose open pull requests end in heads: each
// of them needs an ok that names it in full, with no back after it that is about this head or
// names no commit, and the merge gate must not have left the ok out. A push after the ok
// makes a commit that nobody has read, also when no report names it.
func OKStandsOn(comments []*Comment, heads []string) bool {
	if len(heads) == 0 {
		return OKStands(comments)
	}
	for _, head := range heads {
		if !okNames(comments, head) {
			return false
		}
	}
	return true
}

func okNames(comments []*Comment, head string) bool {
	if StandingBack(comments, head) != nil {
		return false
	}
	ok := false
	for _, c := range inOrder(comments) {
		switch {
		case c.Review == nil || c.Review.Late || c.Review.NoSecondOpinion:
		case c.Review.Accepts():
			ok = ok || strings.EqualFold(c.Review.SHA, head)
		case c.Review.Verdict != ReviewOK && c.Review.MayBeAbout(head):
			ok = false
		}
	}
	return ok
}
