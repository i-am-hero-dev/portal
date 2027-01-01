package model

import (
	"slices"
	"time"
)

// ByDecision dates each review that says when it was decided by that time, and orders the
// comments by it: the comment of a verdict can be made long after it counts.
func ByDecision(comments []*Comment) {
	for _, c := range comments {
		c.DateByDecision()
	}
	slices.SortStableFunc(comments, func(a, b *Comment) int { return a.CreatedAt.Compare(b.CreatedAt) })
}

// DateByDecision gives a review that says when it was decided that time.
func (c *Comment) DateByDecision() {
	if c.Review != nil && !c.Review.DecidedAt.IsZero() {
		c.PublishedAt, c.CreatedAt = c.Published(), c.Review.DecidedAt
	}
}

// Published is when the comment was made, also after DateByDecision: a look at what is
// new goes by this time.
func (c *Comment) Published() time.Time {
	if c.PublishedAt.IsZero() {
		return c.CreatedAt
	}
	return c.PublishedAt
}
