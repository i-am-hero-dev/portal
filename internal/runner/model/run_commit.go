package model

import (
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// CodexCommits is what a runner lists among its pipelines when its hosted Codex
// sessions can review one commit of a task. The run itself is a CodexPipeline
// one; nobody picks this name for a task.
const CodexCommits = "codex-commit@v1"

// CodexBriefs is listed by a runner that gives such a session its brief. An older
// one would leave it out, and the commit would only be read once more.
const CodexBriefs = "codex-brief@v1"

// CodexDecisions is listed by a runner whose session can answer a decision
// comment. An older one would judge the task instead.
const CodexDecisions = "codex-decision@v1"

// CodexReadings is listed by a runner whose session can read the text of a task
// before anybody works on it. An older one would judge the task instead.
const CodexReadings = "codex-reading@v1"

// ReportReviews and ClaudeReports are listed by a runner whose Codex and Claude sessions can
// review a hand-over that has no commit. An older one would judge the task instead.
const (
	ReportReviews = "codex-report@v1"
	ClaudeReports = "claude-report@v1"
)

// ClaudeCommits is listed by a runner whose hosted Claude sessions can review one
// commit of a task: the work of Codex, which Codex must not judge itself.
const ClaudeCommits = "claude-commit@v1"

// ReviewPromptFile is where the runner of such a session puts what it is asked to do,
// in the folder it works in: too long for an argument of its command line.
const ReviewPromptFile = "review.md"

// CommitReviewWait is how long such a run waits for a busy machine: less than
// the time a review has, so that there is some left for the reviewer.
const CommitReviewWait = time.Hour

// CommitReview is what a hosted session reviews: one commit of its task.
type CommitReview struct {
	// ReviewID is the review in progress that the verdict answers.
	ReviewID  bson.ObjectID `bson:"reviewID"`
	ProjectID bson.ObjectID `bson:"projectID"`
	SHA       string        `bson:"sha"` // as the review was started with, 7 to 40 digits
	// Model is the Claude model that reviews; "" = Codex does.
	Model string `bson:"model,omitempty"`
	// Brief says what to look at beside the usual, such as a measurement.
	Brief string `bson:"brief,omitempty"`
	// BriefNote: Brief is the note on a merge of the default branch, which the runner drops
	// when that branch has the commit by the time it checks it out.
	BriefNote bool `bson:"briefNote,omitempty"`
	// Measure: do only what Brief asks, the code of the commit has its ok already.
	Measure bool `bson:"measure,omitempty"`
	// Files are those the change of the commit touches, as the runner read them from its
	// clone; nil when they are not known.
	Files []string `bson:"files,omitempty"`
	// Earlier is the back this review follows up on, nil for a first review.
	Earlier *EarlierBack `bson:"earlier,omitempty"`
	// Round is the number of this review of the task: from the second on, a should sends
	// nothing back. 0 when not known.
	Round int `bson:"round,omitempty"`
	// BackAt is when the review started that gave the back in force, or its verdict when
	// no start was stored; zero without one. An edit of the description after it is news
	// to the reviewer. It is apart from Earlier, which is nil also when a back of another
	// reviewer or on this same commit stands: then the change is read as a whole.
	BackAt time.Time `bson:"backAt,omitempty"`
	// Agreed are all decisions two models settled on the task, the oldest first.
	Agreed []AgreedDecision `bson:"agreed,omitempty"`
	// Fresh: the task text is built again when a runner takes the run or relaunches it,
	// from Context and the task as it is then, so a review that waited in the queue
	// reads the description in force. False in runs of before: their text stays.
	Fresh bool `bson:"fresh,omitempty"`
	// Context and Tail are what goes before the task text, built from the comments at
	// the start: the owner's answers and what people wrote, then the tasks that check
	// it later, older points and the line "Description". The scenarios taken out of the
	// task go between them, from the task as the lease reads it.
	Context string `bson:"context,omitempty"`
	Tail    string `bson:"tail,omitempty"`
	// Decision is the comment on its task that the session answers with one of the
	// same type. ReviewID is that comment too and SHA is empty: it reviews nothing.
	Decision bson.ObjectID `bson:"decision,omitempty"`
	// VerdictCode is what the verdict has to name. The runner makes it and tells it to
	// the reviewer when the search for findings is over. "" from an older runner.
	VerdictCode string `bson:"verdictCode,omitempty"`
	// Reading: the session reads the text of its task (taskmodel.Reading, with this
	// id) before anybody works on it. ReviewID is that id too and SHA is empty.
	// ReadHash is the text it got.
	Reading  bson.ObjectID `bson:"reading,omitempty"`
	ReadHash string        `bson:"readHash,omitempty"`
	// Report is the hand-over comment that is reviewed, when it has no commit. SHA is empty.
	Report bson.ObjectID `bson:"report,omitempty"`
	// Cause is what a review of a commit without a verdict stopped at, kept once: see EndCause.
	Cause string `bson:"cause,omitempty"`
	// NoVerdict: the task has a comment that the run ended without one.
	NoVerdict bool `bson:"noVerdict,omitempty"`
	// NoVerdictAt is when it was stored that a review of a commit or a decision round ended
	// without an answer: the orchestrator is told of it. Nil in old runs and for readings.
	NoVerdictAt *time.Time `bson:"noVerdictAt,omitempty"`
	// Past is of the newest start of the review, nil before the first one and with an
	// older runner.
	Past *PastPoints `bson:"past,omitempty"`
}

// ReviewPaidBy is the project whose day budget pays for this review, zero when the
// run is none or, as an old one, does not say.
func (r *Run) ReviewPaidBy() bson.ObjectID {
	if r.CommitReview != nil {
		return r.CommitReview.ProjectID
	}
	return r.ReviewOf
}

// IsReview reports whether the run judges work or answers a decision about it.
func (r *Run) IsReview() bool {
	return r.CommitReview != nil || r.Review != nil || r.ReviewsEpic()
}

// EarlierBack is what an earlier review of the task sent it back for.
type EarlierBack struct {
	SHA string `bson:"sha" json:"sha"` // the commit that was reviewed
	// Points are its findings, one line each, as the reviewer wrote them.
	Points []string `bson:"points" json:"points"`
	// Checked is what it says it looked at, with the cells of its table that hold.
	Checked []string `bson:"checked,omitempty" json:"checked,omitempty"`
	// Commits are those of all hand-overs. The runner takes the new ones among
	// them for the fix, also when their message does not name the task.
	Commits []string `bson:"commits,omitempty" json:"commits,omitempty"`
}

// AgreedDecision is a decision on the task: the comments that made it, the last of
// which agrees.
type AgreedDecision struct {
	Comments []DecisionComment `bson:"comments" json:"comments"`
}

// DecisionComment is one of them, as it was when the review was started.
type DecisionComment struct {
	ID    string    `bson:"id" json:"id"`
	By    string    `bson:"by" json:"by"`
	Model string    `bson:"model" json:"model"`
	At    time.Time `bson:"at" json:"at"`
	Text  string    `bson:"text" json:"text"`
}

// NoVerdictField is the stored name of CommitReview.NoVerdict.
const NoVerdictField = "reviewCommit.noVerdict"

// VerdictCodeField is the stored name of CommitReview.VerdictCode.
const VerdictCodeField = "reviewCommit.verdictCode"

// NoVerdictAtField is the stored name of CommitReview.NoVerdictAt.
const NoVerdictAtField = "reviewCommit.noVerdictAt"

// CommitLane is the lane of the run: a task has one review in progress, and the
// run of one that was replaced may still be ending.
func CommitLane(reviewID bson.ObjectID) string { return "commit-review-" + reviewID.Hex() }

// commitReviewer starts with the prefix of every Codex session, because its
// verdict counts like that of any other Codex session.
const commitReviewer = "codex-run-"

// claudeReviewer is the same for a hosted Claude session, whose verdict is none of
// Codex.
const claudeReviewer = "claude-run-"

// ClaudeReviewer is the session id of the Claude run that reviews a commit.
func ClaudeReviewer(runID bson.ObjectID) string { return claudeReviewer + runID.Hex() }

// ReviewerID is the session id that the verdict of the run is given under.
func (r *Run) ReviewerID() string {
	if r.CommitReview != nil && r.CommitReview.Model != "" {
		return ClaudeReviewer(r.ID)
	}
	return CommitReviewer(r.ID)
}

// CommitReviewer is the session id of the Codex run that reviews a commit.
func CommitReviewer(runID bson.ObjectID) string { return commitReviewer + runID.Hex() }

// CommitReviewerRun is the run of either session id; false for any other one.
func CommitReviewerRun(sessionID string) (bson.ObjectID, bool) {
	hex, ours := strings.CutPrefix(sessionID, commitReviewer)
	if !ours {
		hex, ours = strings.CutPrefix(sessionID, claudeReviewer)
	}
	id, err := bson.ObjectIDFromHex(hex)
	return id, ours && err == nil
}
