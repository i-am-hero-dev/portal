package release

import (
	"slices"
	"time"

	taskmodel "iamhero.dev/internal/task/model"
)

// OKStands reports whether an ok that counts is on the commit head, a full sha, and nothing
// said since takes it away. why is for the one who asks, "" when the ok stands. An ok that
// the merge gate left out as the author's own does not count.
func OKStands(key, head string, said []*taskmodel.Comment) (why string) {
	said = slices.DeleteFunc(slices.Clone(said), func(c *taskmodel.Comment) bool {
		return c.Review == nil || c.Review.Foreign || c.MergedFrom != ""
	})
	all := make([]Verdict, 0, len(said))
	for _, c := range said {
		all = append(all, VerdictOf(key, c))
	}
	if block := StandingBack(key, head, all); block != nil {
		return block.Detail
	}
	said = slices.DeleteFunc(said, func(c *taskmodel.Comment) bool {
		return c.Review.Verdict == taskmodel.ReviewOK && c.Review.NoSecondOpinion
	})
	verdicts := make([]Verdict, 0, len(said))
	newest := -1
	for i, c := range said {
		v := VerdictOf(key, c)
		verdicts = append(verdicts, v)
		if v.AcceptsHead(head) && (newest < 0 || !c.CreatedAt.Before(said[newest].CreatedAt)) {
			newest = i
		}
	}
	if block := JudgeNewest(key, head, verdicts); block != nil {
		return block.Detail
	}
	if newest < 0 || BackWithoutCommit(said, head, said[newest].CreatedAt) != nil {
		return "a review after the ok sent " + key + " back and names no commit"
	}
	return ""
}

// BackWithoutCommit finds a back that is as new as the ok given at okAt or newer, names no
// commit and may be about the head. A release passes it over. A merge does not: every back
// is saved without its commit first, and the one of a reviewer who started no review stays
// so. A late one, which answers a review that was over, holds nothing once it is marked;
// one that takes the reviewer's own ok back holds only the commit of that ok.
func BackWithoutCommit(said []*taskmodel.Comment, head string, okAt time.Time) *taskmodel.Comment {
	i := slices.IndexFunc(said, func(c *taskmodel.Comment) bool {
		r := c.Review
		return r.Verdict == taskmodel.ReviewBack && r.SHA == "" && !r.Late && r.MayBeAbout(head) && !c.CreatedAt.Before(okAt)
	})
	if i < 0 {
		return nil
	}
	return said[i]
}
