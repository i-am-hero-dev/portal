package model

import (
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// ReportToReview is the newest hand-over when it names no commit and no commit reported before
// waits for its ok, so that the report itself is what a review reads; nil otherwise.
func ReportToReview(comments []*Comment) *Comment {
	if c := NewestHandOverComment(comments); c != nil && len(c.Report.Commits) == 0 {
		code := slices.DeleteFunc(slices.Clone(comments), func(c *Comment) bool { return c.Review != nil && c.Review.ofReport() })
		if len(ReportedCommits(code)) == 0 || OKStands(code) {
			return c
		}
	}
	return nil
}

// UnreadReport is ReportToReview while no verdict that counts has read it, nil otherwise.
func UnreadReport(comments []*Comment) *Comment {
	if c := ReportToReview(comments); c != nil && !ReportAnswered(comments, c.ID) {
		return c
	}
	return nil
}

// ofReport: the verdict is about a hand-over without a commit, never about a commit.
func (r *Review) ofReport() bool { return !r.Report.IsZero() }

// roundID is the work a verdict is about: the commit, or the report that was read.
func (r *Review) roundID() string {
	if r.ofReport() {
		return "report:" + r.Report.Hex()
	}
	return r.SHA
}

// ReportAnswered: a verdict that counts reviewed the hand-over with this id.
func ReportAnswered(comments []*Comment, report bson.ObjectID) bool {
	for _, c := range comments {
		if c.Review != nil && c.Review.Report == report && !c.Review.Late && !c.Review.ReviewerUnknown {
			return true
		}
	}
	return false
}
