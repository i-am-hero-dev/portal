// Package model — review.go defines reviews: a structured verdict on work
// handed over for review, written by the owner's agent or any
// other agent. Stored as a comment of type "review" (body = the same
// review as markdown, for webhooks and the activity log); the task page
// shows the latest one as a card next to the report.
package model

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// A review comment has type CommentReview (comment.go). Older ones are
// plain text (Review nil); structured ones carry Review.

// Review verdicts.
const (
	ReviewOK   = "ok"   // accepted: stays in review for the owner
	ReviewBack = "back" // more work: the task goes back to in_progress
)

// MaxReviewSummary is how many characters a summary may have.
const MaxReviewSummary = 300

// Point severities. A should is a fault of the change that a user or production meets on a
// path it makes or touches; it sends a task back in its first review only.
const (
	SeverityBlocker = "blocker" // the Done is not met
	SeverityShould  = "should"  // a reachable fault, see above
	SeverityNit     = "nit"     // optional
)

// Review is the structured part of a review comment.
type Review struct {
	Submission string        `bson:"submission,omitempty" json:"-"`
	Verdict    string        `bson:"verdict"              json:"verdict"`
	Summary    string        `bson:"summary"              json:"summary"`
	Points     []ReviewPoint `bson:"points,omitempty"     json:"points,omitempty"`
	// FollowUps are findings that do not send the task back: new in a review after a
	// back, no blocker and outside the last fix. Only findings above a nit go to
	// FollowUpTask (its key).
	FollowUps    []ReviewPoint `bson:"followUps,omitempty" json:"followUps,omitempty"`
	FollowUpTask string        `bson:"followUpTask,omitempty" json:"followUpTask,omitempty"`
	// Unfiled holds findings above a nit until their task key is recorded.
	Unfiled []ReviewPoint `bson:"unfiled,omitempty" json:"-"`
	// UnfiledOf is the asked review that Unfiled waits for; nil: a check, which waits for none.
	UnfiledOf *ReviewRun `bson:"unfiledOf,omitempty" json:"-"`
	// Checked is what the reviewer looked at and how (prod, browser, tests);
	// NotChecked what they could not or did not.
	Checked    []string `bson:"checked,omitempty"    json:"checked,omitempty"`
	NotChecked []string `bson:"notChecked,omitempty" json:"notChecked,omitempty"`
	// Answers are what the reviewer found out about @manual scenarios. They count for
	// the task only with an ok that counts.
	Answers []ScenarioResult `bson:"answers,omitempty" json:"answers,omitempty"`
	// WaitsFor, of a back: nothing can be done before a deploy or the end of a
	// measurement. The task is on hold until then, see BackWaits.
	WaitsFor *HeldReason `bson:"waitsFor,omitempty" json:"waitsFor,omitempty"`
	// SHA is the commit the reviewer read, as start_review recorded it (7 to
	// 40 lower-case hex digits). Empty when the verdict answers no recorded
	// review: then nobody knows which commit it is about.
	SHA string `bson:"sha,omitempty" json:"sha,omitempty"`
	// Report is the hand-over without a commit that was reviewed: the verdict speaks for it alone.
	Report bson.ObjectID `bson:"report,omitempty" json:"report,omitempty"`
	// Repo is owner/name of the reviewed commit, lower case, "" when nobody knew it when the
	// verdict was saved.
	Repo string `bson:"repo,omitempty" json:"-"`
	// AskedSHA is the commit that the review was started for. It is not stored: SHA is,
	// once the verdict counts. CreateReview finds Repo by it.
	AskedSHA string `bson:"-" json:"-"`
	// StartedAt is when the review was started, zero when nobody knows: SHA was the work then.
	StartedAt time.Time `bson:"startedAt,omitempty" json:"startedAt,omitzero"`
	// Again is why the commit was reviewed once more after a verdict on it.
	Again string `bson:"again,omitempty" json:"again,omitempty"`
	// ReviewerUnknown: the client did not say which session it is, so it may be
	// the one that did the work. Such an ok accepts nothing. Not set on reviews
	// from before this was asked.
	ReviewerUnknown bool `bson:"reviewerUnknown,omitempty" json:"reviewerUnknown,omitempty"`
	// Late is set on a back whose review had ended or was replaced before, from a
	// reviewer who gave no ok on the commit of it, and on a verdict beside an ok that
	// stands (StandsBeside), at a foreign commit or at one that a newer one replaced. It stays as a record, names no commit and decides nothing.
	Late bool `bson:"late,omitempty" json:"late,omitempty"`
	// Foreign: the commit it was given at is not the work of the task, or its review
	// was over: ended with end_review, or its commit replaced by a newer one (SetAside).
	Foreign bool `bson:"foreign,omitempty" json:"foreign,omitempty"`
	// Over and BackStays say why a set-aside verdict decides nothing, see WhyVoid: its review
	// was over, or the back of another reviewer on its commit stands.
	Over      bool `bson:"over,omitempty" json:"-"`
	BackStays bool `bson:"backStays,omitempty" json:"-"`
	// DecidedAt is when the hub stored the verdict of a hosted run, before its comment.
	DecidedAt time.Time `bson:"decidedAt,omitempty" json:"-"`
	// About is set beside Foreign for a commit of the main branch: the verdict is about that
	// commit alone. Only the release reads it. It is not SHA, so that nothing else does.
	About string `bson:"about,omitempty" json:"about,omitempty"`
	// NoSecondOpinion: the merge gate found that this ok does not let its commit be
	// merged, because the reviewer's model did the work too or is not known. The gate
	// writes it at each look, so it goes away when more is known.
	NoSecondOpinion bool `bson:"noSecondOpinion,omitempty" json:"noSecondOpinion,omitempty"`
	// TakesBack is set instead when the reviewer did give one: the commit of that
	// review. The back takes the ok on this commit away and says nothing about another.
	// It is not SHA, so that a release passes over it like over every late verdict.
	TakesBack string `bson:"takesBack,omitempty" json:"takesBack,omitempty"`
	// Round is the number of this review of the task (ReviewsBefore), 1 for the first; 0 counts as 1. Set by the caller before Normalize, and stored: who
	// reads the verdict later sees the round it was settled in, whatever came since.
	Round int `bson:"round,omitempty" json:"-"`
	// Stored, because the verdict is looked at again when it is posted. NewCases: Normalize
	// made follow-ups of points. WasBack: that left an ok of a back.
	NewCases bool `bson:"newCases,omitempty" json:"-"`
	WasBack  bool `bson:"wasBack,omitempty" json:"-"`
	leftBack bool // see LeftBack
}

// Accepts reports whether the verdict is an ok that counts.
func (r *Review) Accepts() bool { return r.Verdict == ReviewOK && !r.ReviewerUnknown && !r.Late }

// MayBeAbout reports whether the verdict is about the commit sha, or may be: it
// says of no commit that it is about that one.
func (r *Review) MayBeAbout(sha string) bool {
	if r.ofReport() { // it is about a report, never about a commit
		return false
	}
	at := r.SHA
	if at == "" {
		at = r.TakesBack
	}
	return at == "" || strings.HasPrefix(at, sha) || strings.HasPrefix(sha, at)
}

// ShortSHA is the first 8 digits of the reviewed commit, "" when not known.
func (r *Review) ShortSHA() string { return r.SHA[:min(8, len(r.SHA))] }

// Normalize trims the review and checks it; errors are plain sentences
// for the agent.
func (r *Review) Normalize() error {
	switch r.Verdict {
	case ReviewOK, ReviewBack:
	default:
		return fmt.Errorf("verdict must be ok or back")
	}
	r.Summary = strings.TrimSpace(r.Summary)
	if r.Summary == "" || len([]rune(r.Summary)) > maxSummaryLen {
		return fmt.Errorf("summary is required, max %d characters", maxSummaryLen)
	}
	if err := cleanPoints(r.Points, "point", maxReportItems); err != nil {
		return err
	}
	followUps := maxReportItems
	// Its points may be among them (StandsBeside, settleNewCases), also in a stored verdict
	// that is posted now: from BlockerFromRound every should is one.
	if r.Late || r.NewCases || r.Round >= BlockerFromRound {
		followUps *= 2
	}
	if err := cleanPoints(r.FollowUps, "follow_up", followUps); err != nil {
		return err
	}
	if err := r.settleNewCases(); err != nil {
		return err
	}
	// With the moved points: what passes here has to pass when it is posted.
	if most := 2 * maxReportItems; len(r.FollowUps) > most {
		return fmt.Errorf("at most %d follow_ups, counting the points that move to them", most)
	}
	for i := range r.FollowUps {
		// A new case of a point that prod hits now lands here too, so only what always
		// sends a task back, and a point that is still open, is refused.
		if f := &r.FollowUps[i]; f.hard() || f.Unfixed && f.sendsBackIn(r.Round) {
			return fmt.Errorf("follow_up %d: lost data, a security hole, a broken main, a merge or deploy without an ok, a regression, and an open point that production hits now are points of a back, never a follow-up", i+1)
		}
	}
	if r.Verdict == ReviewBack && len(r.Points) == 0 {
		return fmt.Errorf("a back verdict needs at least one point saying what to fix")
	}
	if r.Verdict == ReviewBack && !slices.ContainsFunc(r.Points, func(p ReviewPoint) bool { return p.Severity != SeverityNit }) {
		return fmt.Errorf("a back needs a blocker or should point: nits alone send nothing back. Nothing was stored: post an ok with the nits in points, or in follow_ups after an earlier back")
	}
	// From the second review only a blocker sends back, and what always does is one.
	for i := range r.Points {
		if r.Round >= BlockerFromRound && r.Points[i].hard() {
			r.Points[i].Severity = SeverityBlocker
		}
	}
	if err := r.checkWaitsFor(); err != nil {
		return err
	}
	for i := range r.Points {
		if r.Verdict == ReviewOK && r.Points[i].sendsBackIn(r.Round) {
			return fmt.Errorf("point %d: an ok cannot have a point that sends the task back. Nothing was stored: post a back with it, or leave it out when it is settled", i+1)
		}
	}
	for _, list := range []*[]string{&r.Checked, &r.NotChecked} {
		clean, err := cleanItems(*list)
		if err != nil {
			return err
		}
		*list = clean
	}
	return nil
}
