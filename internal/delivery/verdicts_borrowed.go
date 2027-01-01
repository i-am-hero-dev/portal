package delivery

import (
	"cmp"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// borrowed keeps of the verdicts of other tasks those that may speak for the work: an ok
// has to name a named commit or an end, a back any commit of the work. A back that names
// none is about what its task has of the work, and nothing else.
func borrowed(said []*taskmodel.Comment, lines []taskmodel.Line, named, work []string, held map[bson.ObjectID][]string) (out []*taskmodel.Comment) {
	pool := addNew(slices.Clone(named), commitsOf(lines))
	for i := range lines {
		pool = addNew(pool, lines[i].Old)
	}
	for _, c := range said {
		if r := c.Review; r != nil {
			pool = addNew(pool, []string{r.SHA})
		}
	}
	var ends []string
	for _, sha := range named {
		if full, one := fullSHA(sha, pool); one {
			ends = addNew(ends, []string{full})
		}
	}
	for i := range lines {
		ends = addNew(ends, lines[i].Ends)
	}
	for _, c := range said {
		r := c.Review
		if r == nil || r.Late || !r.Report.IsZero() {
			continue
		}
		at := cmp.Or(r.SHA, r.TakesBack)
		switch {
		case r.Verdict == taskmodel.ReviewOK:
			// An ok that the merge gate left out as the author's own is nobody's ok.
			if full, one := fullSHA(r.SHA, pool); one && !r.NoSecondOpinion && namesOne(full, ends) {
				out = append(out, about(c, full))
			}
		case at == "":
			for _, sha := range held[c.TaskID] {
				out = append(out, about(c, sha))
			}
		case namesOne(at, work):
			out = append(out, c)
		}
	}
	return out
}

// fullSHA is the whole hash that at is short for, at itself when the pool has none;
// false when it fits two commits. Under 7 digits stand for nothing.
func fullSHA(at string, pool []string) (string, bool) {
	found := ""
	for _, sha := range pool {
		if len(at) < 7 || len(sha) != 40 || !strings.HasPrefix(sha, at) {

			continue
		}
		if found != "" && found != sha {
			return "", false
		}
		found = sha
	}
	return cmp.Or(found, at), true
}

// namesOne: one of the two is the other written short, with 7 digits or more.
func namesOne(at string, shas []string) bool {
	return len(at) >= 7 && slices.ContainsFunc(shas, func(sha string) bool {
		return strings.HasPrefix(sha, at) || len(sha) >= 7 && strings.HasPrefix(at, sha)
	})
}

// about is the comment with its verdict on the commit sha, a copy when it said otherwise.
func about(c *taskmodel.Comment, sha string) *taskmodel.Comment {
	if c.Review.SHA == sha {
		return c
	}
	copied, review := *c, *c.Review
	review.SHA, copied.Review = sha, &review
	return &copied
}
