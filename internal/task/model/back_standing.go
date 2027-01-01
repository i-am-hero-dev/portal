package model

import (
	"cmp"
	"slices"
	"strings"

	"iamhero.dev/pkg/actor"
)

// Reviewer is who gave a verdict, as far as taking a back away goes.
type Reviewer struct {
	// ID is the session that gave it, "" when two of them could not be told apart: all
	// hosted runs post under one name.
	ID     string
	Person bool
}

// Reviewer says who gave the verdict of the comment. A read of verdicts that leaves out
// authorType gets no person here, so it fails closed.
func (c *Comment) Reviewer() Reviewer {
	by := Reviewer{Person: c.AuthorType == string(actor.TypeUser)}
	if strings.Contains(c.AuthorID, "#") {
		by.ID = c.AuthorID
	}
	return by
}

// Answers reports whether a later ok of by takes the back away: the one who sent the work
// back says that it is settled, or a person. Asking for a review again gives no such right.
func (by Reviewer) Answers(back Reviewer) bool {
	return by.Person || by.ID != "" && by.ID == back.ID
}

// StandingBack is the newest back that names the commit head and that no later ok answers, nil
// when there is none. An ok answers it only with the full id of the commit; a verdict that a
// merge brought from another task counts for neither side.
func StandingBack(comments []*Comment, head string) *Comment {
	var standing []*Comment
	for _, c := range inOrder(comments) { // backs of one millisecond come after its oks
		r := c.Review
		if r == nil || r.Late || c.ImportedVerdict() || !hasCommit([]string{strings.ToLower(cmp.Or(r.SHA, r.TakesBack))}, strings.ToLower(head)) {
			continue
		}
		switch {
		case r.Verdict == ReviewBack:
			standing = append(standing, c)
		case r.Accepts() && namesInFull(r.SHA, head):
			standing = slices.DeleteFunc(standing, func(back *Comment) bool { return c.Reviewer().Answers(back.Reviewer()) })
		}
	}
	if len(standing) == 0 {
		return nil
	}
	return standing[len(standing)-1]
}
