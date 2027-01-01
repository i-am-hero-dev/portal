package model

import (
	"maps"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Limits of the hand-off records' texts.
const (
	MaxHandoffName = 100 // reviewer, model, session name
	MaxHandoffNote = 200 // why this task went to this session
)

// Assignment says a task was handed to an agent session that has not claimed
// it yet: "task X was given to session S by message M". It ends when the task
// is claimed, when it is withdrawn or refused, or at ExpiresAt. It is not a
// claim: the holder has not agreed to do the work.
type Assignment struct {
	// ID tells this assignment from a later one, so a late change to an old
	// record never touches its successor.
	ID        bson.ObjectID `bson:"id"        json:"id"`
	SessionID string        `bson:"sessionID" json:"sessionID"`
	// SessionName is what the session was called when it got the task. Empty in
	// a shared tenant: the name is its owner's, the other members see the id.
	SessionName string `bson:"sessionName,omitempty" json:"sessionName,omitempty"`
	// MessageID is the message that carries the task. It is chosen before the message is
	// sent, so an acknowledgement finds the assignment however early it comes.
	MessageID string `bson:"messageID,omitempty" json:"messageID,omitempty"`
	// SeenAt is when the session acknowledged the message; nil: not yet. It is stored here and
	// not only on the message, so a withdrawal can depend on it in one write.
	SeenAt *time.Time `bson:"seenAt,omitempty"   json:"seenAt,omitempty"`
	Note   string     `bson:"note,omitempty"      json:"note,omitempty"`
	// Settle is the reading that sent the text back, when the session was handed the text
	// only: to settle its points, not to do the work. No agent claims the task meanwhile.
	Settle     *bson.ObjectID `bson:"settle,omitempty" json:"settle,omitempty"`
	ByID       string         `bson:"byID"                json:"byID"`
	ByName     string         `bson:"byName,omitempty"    json:"byName,omitempty"`
	AssignedAt time.Time      `bson:"assignedAt"          json:"assignedAt"`
	// Recalled: see AssignmentEnd.Recalled.
	Recalled  bool      `bson:"recalled,omitempty" json:"-"`
	ExpiresAt time.Time `bson:"expiresAt"           json:"expiresAt"`
}

// MaxAssignmentTTL is the longest an assignment can last.
const MaxAssignmentTTL = 24 * time.Hour

// StoreBefore is from when on the message of a is not stored any more: MaxAssignmentTTL after
// its id was made. Without an id that says when, it is never stored.
func (a *Assignment) StoreBefore() time.Time {
	id, err := bson.ObjectIDFromHex(a.MessageID)
	if err != nil {
		return time.Time{}
	}
	return id.Timestamp().Add(MaxAssignmentTTL)
}

// HandOutActor and WorkNote mark an assignment that iamhero's hand-out of work made.
const (
	HandOutActor = "orchestrator"
	WorkNote     = "nobody had it"
)

// Refusal says that a session gave a task back that was handed to it, or that a person
// took it away. An assignment that runs out, or that an orchestrator run withdraws, is none.
type Refusal struct {
	SessionID string    `bson:"sessionID"`
	At        time.Time `bson:"at"`
	// AssignedAt is when the task was handed to it, zero in one from before that was stored.
	AssignedAt time.Time `bson:"assignedAt,omitempty"`
	// Declined: iamhero ended the assignment, because the session had seen it, ended its
	// turn and did not claim the task. Comment is the last one it wrote on the task since it
	// was handed to it, nil when it wrote none.
	Declined bool           `bson:"declined,omitempty"`
	Comment  *bson.ObjectID `bson:"comment,omitempty"`
	// Silent: iamhero ended the assignment, because the message was delivered and the
	// session showed no activity since.
	Silent bool `bson:"silent,omitempty"`
}

// WorkRefusal says that a session gave back, or did not take, work of the hand-out. Unlike
// Refusal it is never replaced: two of them end the hand-out to the session.
type WorkRefusal struct {
	SessionID string    `bson:"sessionID"`
	At        time.Time `bson:"at"`
}

// Decline ends an assignment that its session saw and did not take, or one of a session
// that went silent, see Refusal.
type Decline struct {
	Assignment bson.ObjectID
	Comment    *bson.ObjectID
	// Asked is how many questions the task had when that was decided: a later one may be why
	// the session waits.
	Asked int
	At    time.Time
	// Silent: the session showed no activity, see Refusal.Silent; else it saw and left it.
	Silent bool
}

// ActiveAt reports whether the assignment still waits for its session at now.
func (a *Assignment) ActiveAt(now time.Time) bool { return a != nil && a.ExpiresAt.After(now) }

// Settles reports whether its session settles the text of the task at now.
func (a *Assignment) Settles(now time.Time) bool { return a.ActiveAt(now) && a.Settle != nil }

// Holder names the session the task waits for: its name, else its id.
func (a *Assignment) Holder() string {
	if a.SessionName != "" {
		return a.SessionName
	}
	return a.SessionID
}

// ReviewHold says a reviewer is reading a task's commit right now. A task has
// at most one, so two reviewers never do the same round. It ends with the
// posted review, when it is dropped, or at ExpiresAt.
type ReviewHold struct {
	ID bson.ObjectID `bson:"id" json:"id"`
	// SHA is the commit under review, its full id. Reviews of before may have 7 digits or more.
	SHA string `bson:"sha"             json:"sha"`
	// Report is the hand-over without a commit under review; SHA is empty then.
	Report bson.ObjectID `bson:"report,omitempty" json:"report,omitempty"`
	// PR is the open pull request that SHA is the last commit of; nil for another commit.
	PR       *ReviewPR `bson:"pr,omitempty"    json:"pr,omitempty"`
	Reviewer string    `bson:"reviewer"        json:"reviewer"`
	Model    string    `bson:"model,omitempty" json:"model,omitempty"`
	// SessionID is the reviewer's session, when it is one.
	SessionID string    `bson:"sessionID,omitempty" json:"sessionID,omitempty"`
	ByID      string    `bson:"byID"                json:"byID"`
	ByName    string    `bson:"byName,omitempty"    json:"byName,omitempty"`
	StartedAt time.Time `bson:"startedAt"           json:"startedAt"`
	ExpiresAt time.Time `bson:"expiresAt"           json:"expiresAt"`
	// CommitOnly: the commit was no work of the task when the review began, but on main.
	// The verdict is for the release and never about the task, whatever is reported since.
	CommitOnly bool `bson:"commitOnly,omitempty" json:"commitOnly,omitempty"`
	// Again is why the commit is reviewed once more after its verdict.
	Again string `bson:"again,omitempty" json:"again,omitempty"`
}

// ReviewPR is the pull request under review.
type ReviewPR struct {
	Repo   string `bson:"repo"           json:"repo"`
	Number int    `bson:"number"         json:"number"`
	URL    string `bson:"url,omitempty"  json:"url,omitempty"`
}

// ActiveAt reports whether the review is still going on at now.
func (r *ReviewHold) ActiveAt(now time.Time) bool { return r != nil && r.ExpiresAt.After(now) }

// Holder names the reviewer, with the model when it is known and different.
func (r *ReviewHold) Holder() string {
	if r.Model == "" || r.Model == r.Reviewer {
		return r.Reviewer
	}
	return r.Reviewer + " (" + r.Model + ")"
}

// ShortSHA is the first 8 digits of the commit under review.
func (r *ReviewHold) ShortSHA() string {
	if !r.Report.IsZero() {
		return "the report"
	}
	return r.SHA[:min(8, len(r.SHA))]
}

// MaxStartedReviews bounds Task.StartedReviews.
const MaxStartedReviews = 20

// StartedReview is a review that was started once. Its id may be made long before it starts.
type StartedReview struct {
	ID  bson.ObjectID `bson:"id"`
	SHA string        `bson:"sha"` // as ReviewHold.SHA
	At  time.Time     `bson:"at,omitempty"`
	// Report: as ReviewHold.Report, for a verdict that comes after the review ended.
	Report bson.ObjectID `bson:"report,omitempty"`
	// CommitOnly: as ReviewHold.CommitOnly, for a verdict that comes after the review ended.
	CommitOnly bool `bson:"commitOnly,omitempty"`
}

// CommitStarts is when the first review of each commit was started. For a review that was
// stored without its start it is the end of the second that its id was made in.
func (t *Task) CommitStarts() map[string]time.Time {
	out := maps.Clone(t.ReviewStarts)
	if out == nil {
		out = map[string]time.Time{}
	}
	for _, r := range t.StartedReviews {
		at := r.At
		if at.IsZero() {
			at = r.ID.Timestamp().Add(time.Second - time.Millisecond)
		}
		if first, ok := out[r.SHA]; !ok || at.Before(first) {
			out[r.SHA] = at
		}
	}
	return out
}

// VerdictCommit names the commit of the last verdict that ended a review. It is
// written in the same update that ends the review, so nobody sees the review gone
// and its verdict without a commit.
type VerdictCommit struct {
	ReviewID  bson.ObjectID `bson:"reviewID"`
	CommentID bson.ObjectID `bson:"commentID"` // the verdict
	SHA       string        `bson:"sha"`       // as ReviewHold.SHA
}

// StartedReviewSHA is the commit of the review with this id, "" when none of the
// last MaxStartedReviews of the task has it.
func (t *Task) StartedReviewSHA(id string) string {
	for _, r := range t.StartedReviews {
		if r.ID.Hex() == id {
			return r.SHA
		}
	}
	return ""
}

// StartedForCommit reports whether the review with this id was started for the release alone.
func (t *Task) StartedForCommit(id string) bool {
	return slices.ContainsFunc(t.StartedReviews, func(r StartedReview) bool { return r.CommitOnly && r.ID.Hex() == id })
}

// TakenBackOn reports whether a later back of the same reviewer about the commit
// sha takes this verdict back: it is an ok on that commit. An ok on another commit
// stands. One that names no commit may be about this one.
func (r *Review) TakenBackOn(sha string) bool {
	return r.Verdict == ReviewOK && r.MayBeAbout(sha)
}
