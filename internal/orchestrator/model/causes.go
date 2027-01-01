package model

import "slices"

var reasonText = map[EventKind]string{
	EventReady: "can be started", EventReview: "handed over", EventBack: "came back from review", EventMoved: "moved to in progress", EventClosed: "closed",
	EventVerdict: "review verdict", EventAnswer: "answer of the owner", EventCommand: "command of the owner",
	EventUntaken: "not taken in time", EventDeclined: "seen and not taken", EventNoVerdict: "no verdict in time", EventStuck: "session went silent",
	EventRead: "text reviewed", EventUnread: "text review without an answer", EventUnanswered: "decision round without an answer", EventAgreedAsked: "asked after both models agreed", EventReadable: "a reader for its text is there",
	EventRunOver: "run ended", EventIdle: "a session is free", EventAsks: "a session asks for work", EventMessage: "a message", EventReviewer: "a reviewer is free", EventGone: "a session was closed", EventFailed: "check or deploy failed",
	EventOn: "turned on", EventGoal: "another goal", EventResumed: "resumed", EventHeartbeat: "heartbeat",
	EventUnreviewed: "in review without a reviewer", EventUnclosed: "approved, not closed", EventUnclaimed: "assigned but not taken",
	EventNobody: "not worked on", EventParked: "its holder works elsewhere", EventHoldsMain: "a commit holds the release",
	EventMerged: "merged", EventConflict: "merge conflict", EventPullFailed: "a check of the pull request failed", EventNotMerged: "approved, not merged",
}

// Cause is one kind of event that woke a run, with the tasks it happened to.
type Cause struct {
	What string
	Keys []string
}

// Causes are the kept reasons of the run in words, one for each kind.
func (l *Log) Causes() []Cause {
	var out []Cause
	for _, r := range l.Woke {
		what, known := reasonText[r.Kind]
		if !known {
			what = string(r.Kind)
		}
		i := slices.IndexFunc(out, func(c Cause) bool { return c.What == what })
		if i < 0 {
			i, out = len(out), append(out, Cause{What: what})
		}
		if r.TaskKey != "" && !slices.Contains(out[i].Keys, r.TaskKey) {
			out[i].Keys = append(out[i].Keys, r.TaskKey)
		}
	}
	return out
}
