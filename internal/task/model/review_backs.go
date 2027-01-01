package model

import (
	"go.mongodb.org/mongo-driver/v2/bson"
)

// ReviewsBefore counts the reviews of the task that have a verdict, a check run too: each
// stored comment is one, whatever it says. own is the comment being posted, so that a retry
// of it is no earlier one.
func ReviewsBefore(comments []*Comment, own bson.ObjectID) int {
	seen := map[bson.ObjectID]bool{}
	for _, c := range comments {
		if c.DeletedAt != nil || c.MergedFrom != "" || c.Review == nil || !c.Review.Decides() {
			continue
		}
		if own.IsZero() || c.ID != own {
			seen[c.ID] = true
		}
	}
	return len(seen)
}

// Decides: the verdict is about this task's work and counts.
func (r *Review) Decides() bool {
	return !r.Foreign && r.About == "" && !r.Late && (r.Verdict != ReviewOK || r.Accepts())
}

// VerdictsNow are the comments with a verdict on what is under review now: those since
// the last hand-over, and those that name the commit sha. A back from before that names
// no commit is about work that was replaced.
func VerdictsNow(comments []*Comment, sha string) []*Comment {
	var out []*Comment
	for _, c := range comments {
		if handsOver(c) {
			out = keepNamed(out, sha)
		}
		if c.Review != nil {
			out = append(out, c)
		}
	}
	return out
}

func keepNamed(comments []*Comment, sha string) []*Comment {
	var out []*Comment
	for _, c := range comments {
		if sha != "" && c.Review.SHA != "" && sameCommit(c.Review.SHA, sha) {
			out = append(out, c)
		}
	}
	return out
}

// handsOver: c reports work that a review can be about.
func handsOver(c *Comment) bool {
	return c.Report != nil && (len(c.Report.Commits) > 0 || c.Report.State == ReportReadyForReview)
}
