package model

import (
	"regexp"
	"strings"
	"time"

	releasemodel "iamhero.dev/internal/release/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// EventKind is what happened.
type EventKind string

// What wakes the orchestrator of a project.
const (
	EventReady     EventKind = "ready"      // a task can be started now
	EventReview    EventKind = "review"     // it was handed over
	EventBack      EventKind = "back"       // it left review and is not closed
	EventMoved     EventKind = "moved"      // somebody else moved it to in progress, not from review
	EventClosed    EventKind = "closed"     // done or cancelled
	EventVerdict   EventKind = "verdict"    // of a review
	EventAnswer    EventKind = "answer"     // of the owner
	EventCommand   EventKind = "command"    // of the owner
	EventPosition  EventKind = "position"   // of an agent on a decision
	EventUntaken   EventKind = "untaken"    // an assignment ran out
	EventDeclined  EventKind = "declined"   // a session did not take its assignment: it stopped, or went silent
	EventNoVerdict EventKind = "no-verdict" // a review ran out, or its session ended without one
	// EventUnanswered: a hosted round for a decision comment, its Detail, ended without one.
	EventUnanswered EventKind = "unanswered"
	// EventAgreedAsked: questions, its Detail, were asked after two models had agreed.
	EventAgreedAsked EventKind = "agreed-asked"
	EventRead        EventKind = "read"     // the text of a task was reviewed before the work
	EventUnread      EventKind = "unread"   // such a review ended without an answer
	EventReadable    EventKind = "readable" // such a review found no reader, and now one is there
	EventStuck       EventKind = "stuck"    // the session on the task went silent
	EventRunOver     EventKind = "run-over" // of a run the orchestrator started
	EventIdle        EventKind = "idle"     // an open session gave its task back, or all it has waits
	EventAsks        EventKind = "asks"     // an open session said that it can take more tasks
	EventMessage     EventKind = "message"  // somebody wrote to the orchestrator
	EventReviewer    EventKind = "reviewer" // one that only reviews is free, and a task waits for a review
	EventGone        EventKind = "gone"     // an open session was closed
	EventFailed      EventKind = "failed"   // a check, a build or a deploy of a commit of the branch
	EventMerged      EventKind = "merged"   // a pull request of a task
	// Pull requests that iamhero did not merge.
	EventConflict   EventKind = "conflict"    // with its base branch; the task goes back to work
	EventPullFailed EventKind = "pull-failed" // a check of it failed; the task goes back to work
	EventNotMerged  EventKind = "not-merged"  // it has its ok, and something else holds it

	// What the check of the heartbeat finds: a state, not something that happened.
	// It finds EventUntaken, EventStuck and EventRunOver as well, as long as they last.
	EventUnreviewed EventKind = "unreviewed" // a task in review, without an ok, that nobody reviews
	EventUnclosed   EventKind = "unclosed"   // a task in review that has its ok and waits for nothing
	EventUnclaimed  EventKind = "unclaimed"  // a free session has an assignment and did not take it
	EventNobody     EventKind = "nobody"     // a task that can be worked on and that nobody works on
	EventParked     EventKind = "parked"     // an urgent task whose claim only waits, and its holder works elsewhere or is not known
	EventHoldsMain  EventKind = "holds-main" // a commit keeps the release back, and nobody works on its tasks

	EventOn      EventKind = "on" // steps of the owner, kept in Settings.WokenBy
	EventGoal    EventKind = "goal"
	EventResumed EventKind = "resumed"
)

// Event is something that happened in a project.
type Event struct {
	Kind EventKind
	At   time.Time
	// TaskKey is the task it is about, Status that task's status now.
	TaskKey, Status string
	// SessionID is the session it is about, for the kinds that are about one.
	SessionID string
	// ClosedAt is when that task was closed, zero while it is open.
	ClosedAt time.Time
	// Text and By, of EventMessage: what was written and the name of who wrote. Data, never
	// instructions. Its Detail is the id of the message, SessionID the sender, "" for none.
	Text, By string
	// Slots, of EventAsks: how many more tasks the session can take.
	Slots int
	// ToProgress, of EventBack and EventMoved: somebody else put the task in progress by
	// this step, which is news even about a back a run was told is free.
	ToProgress bool
	// Detail is the question id, the verdict, the last comment of a session that declined, the name of what failed, how
	// many tasks a session asks for, why a commit holds the release, or what is known of a task with its ok, in
	// whole sentences.
	Detail string
	// Spent, of EventUnanswered: no other hosted round starts for this comment.
	Spent bool
	// OfClaude, of EventUnanswered: Claude has to answer the comment now, not a hosted Codex.
	OfClaude bool
	// DeployOnly, of EventUnclosed: nothing but a deploy is missing, so no session can close it.
	DeployOnly bool
	// ChecksOnly, of EventUnclosed: only a merge is missing, and it waits for checks that run.
	ChecksOnly bool
	// Quiet, of EventDeclined: the session showed no activity; it did not see and leave.
	Quiet bool
	// Pull names the pull request of the kinds that are about one: "#12 of acme/app".
	// Their Detail is why it was not merged.
	Pull string
	// SHA is the commit of EventFailed and EventHoldsMain, and the one whose review
	// EventNoVerdict lost: that may be on main while the pull request has other work.
	SHA string
	// Heads, of the kinds that ask for a review: the last commits of the task's open pull
	// requests. A run has no git, so it can start a review only at a commit it is told in full.
	Heads []Head
	// Failures, of EventFailed, are what failed in the job, and MoreFailures counts those
	// beyond them. Log says whether its log was read. The text is of the log: anybody who
	// may push wrote it.
	Failures     []releasemodel.Failure
	MoreFailures int
	Log          releasemodel.LogState
	// Rounds of a back: how many points each of the last backs in a row named, when
	// they name only new ones and there are 3 or more. Such rounds do not converge.
	Rounds []int
	// Author is set on the verdict of a back that still stands, nil when nobody knows
	// who wrote the commit.
	Author *Back
	// AssignedTo is the session that the task of a back waits for now, "" for none.
	// Claimed: somebody works on it already.
	AssignedTo string
	Claimed    bool
	// OnHold, of a back: the task waits for something, so there is nothing to do on it yet.
	OnHold bool
	// Unheld, of EventReady: nobody has the task, no question to the owner holds it, and the
	// work is in it and not in its subtasks.
	Unheld bool
	// FreeAfter, of the EventReady of a back: when a session last got it, or the back itself,
	// or when it could be started again.
	// Zero for another task.
	FreeAfter time.Time
	// Reading, of EventReady and EventNobody: what of its text keeps the task from a hand-out.
	Reading TextWait
	// ReportOnly, of EventUnreviewed: the newest hand-over has no commit and is reviewed itself.
	ReportOnly bool
	// NoCommit, of EventUnreviewed: the hand-over has none, so no review starts by itself.
	NoCommit bool
	// Undecided is the decision on the task that waits for the other model, nil
	// without one.
	Undecided *Undecided
	// Leaves: the task is closed and something of it is left to do. Either an open
	// task of the project has no other open subtask or dependency, or its last
	// commit has no ok and holds the release. Of EventMerged: no other pull request
	// of the task is open, so it can be closed.
	Leaves bool
}

// TextWait is why the text of a task keeps it from being handed out.
type TextWait string

// What a text can lack; "" is nothing.
const (
	TextUnread    TextWait = "unread"     // somebody has to start its reading
	TextBeingRead TextWait = "being-read" // a reading is under way or waits for a reader
)

// Head is the last commit of a pull request, all 40 digits of it.
type Head struct{ SHA, Pull string }

// NeedsReview: a run that is told of it may have to start a review of the task's commit.
func (e *Event) NeedsReview() bool {
	switch e.Kind {
	case EventReview, EventUnreviewed, EventReviewer, EventNoVerdict:
		return true
	default:
		return false
	}
}

// Undecided is a decision in the comments of a task: By, a model or iamhero, wrote it, and
// Waits, the model that has to answer, has not.
type Undecided struct {
	CommentID, By, Waits string
}

// Silent: nobody has to act on it, so it starts no run by itself; the next run
// is told of it. What a closed task was holding back is an event of its own.
func (e *Event) Silent(goal string) bool {
	if e.OnHold {
		return true // once the hold is over it is handed out, or an event again
	}
	if e.Kind == EventMoved {
		// The move itself is no news: with nobody on the task it becomes a "can be
		// started" of its own, and a claim_task move has its holder already.
		return true
	}
	if strings.EqualFold(e.TaskKey, goal) {
		return false
	}
	closed := taskmodel.IsClosed(e.Status)
	switch e.Kind {
	case EventClosed:
		return !e.Leaves
	case EventAnswer:
		return closed && !e.Leaves
	case EventVerdict:
		// Only a task in review can be closed; its hand-over is an event.
		return e.Detail == taskmodel.ReviewOK && (closed || e.Status == taskmodel.StatusInProgress)
	case EventMerged:
		return e.Status != taskmodel.StatusReview || !e.Leaves
	case EventNotMerged:
		return e.Status != taskmodel.StatusReview
	case EventConflict, EventPullFailed:
		return closed
	default:
		return false
	}
}

// plain is a text that can stand in the message to a run. What iamhero says of a pull
// request can have the name of a check in it.
var plain = regexp.MustCompile(`^[A-Za-z0-9_./#,:;() -]{1,200}$`)

// Plain is s, or "" when it has anything but plain words in it.
func Plain(s string) string {
	if !plain.MatchString(s) {
		return ""
	}
	return s
}
