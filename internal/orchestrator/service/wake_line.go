package service

import (
	"fmt"
	"strconv"
	"strings"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/gitsha"
)

// rounds says that the reviews of the task do not converge, "" when they do.
func rounds(e *model.Event) string {
	if len(e.Rounds) == 0 {
		return ""
	}
	counts := make([]string, len(e.Rounds))
	for i, n := range e.Rounds {
		counts[i] = strconv.Itoa(n)
	}
	return fmt.Sprintf(", and the rounds do not converge: %d backs in a row with %s points, after the first one only new points", len(counts), strings.Join(counts, ", "))
}

// whose says which session has a task that came back, or else whose commit it was.
func whose(e *model.Event) string {
	if e.OnHold {
		return ", and it is on hold until what it waits for is there: nothing to do on it now"
	}
	if e.Claimed {
		return ", and a session works on it already: leave it there"
	}
	if e.AssignedTo != "" {
		return ", and it is assigned to session " + plainSession(e.AssignedTo) + ": leave it there unless \"To move\" names it"
	}
	return author(e.Author)
}

// author says whose commit was sent back, "" when nobody knows.
func author(b *model.Back) string {
	if b == nil {
		return ""
	}
	s := ", its author is session " + plainSession(b.SessionID) + ", which "
	switch {
	case b.Declined:
		return s + "does not have it any more since the back: any free session for tasks can take it"
	case b.State == model.AuthorGone:
		return s + "is gone: any free session for tasks can take it"
	}
	if b.State == model.AuthorBusy {
		return s + "is busy: a free session for tasks can take it. With none free leave it, iamhero gives it to the first one that is"
	}
	return s + "is free: assign it there"
}

// pull says what became of a pull request of the task.
func pull(e *model.Event) string {
	name := model.Plain(e.Pull)
	if name == "" {
		name = "of another name"
	}
	name = "pull request " + name
	why := "a comment on the task says why"
	if e.Detail != "" {
		why = "'" + e.Detail + "'" // names of checks and files are in it: a quote has none inside
	}
	switch e.Kind {
	case model.EventMerged:
		if e.Leaves {
			return "had its last " + name + " merged: iamhero closes it by itself when nothing is missing, and comments what is"
		}
		return "had " + name + " merged, and another one is open"
	case model.EventConflict:
		return "has a conflict in " + name + ": the branch has to be brought up to date with its base"
	case model.EventPullFailed:
		return "has " + name + " with a check that did not pass: " + why
	default:
		if e.Detail == deliverymodel.SessionMerges {
			return "has its ok and green checks, and iamhero leaves the merge of " + name + " to a session: give it in this run with assign_task to a session for tasks, and ask nobody. " +
				mergeText(e) + "; then do the steps on a machine that are left. A step that spends money, deletes real data, publishes or changes what anyone may do needs the owner's yes all the same"
		}
		if e.Detail == deliverymodel.OwnerMergesWait {
			why += ". When the comment on the task says that it limits what agents may do, ask the owner once for this permission. Their yes is only that: after it give the merge to a session for tasks. " + mergeText(e)
		}
		return "has its ok, but " + name + " is not merged, because: " + why
	}
}

func line(e *model.Event) string {
	s, session := e.TaskKey+" ", plainSession(e.SessionID)
	switch {
	case e.Kind == model.EventUnanswered:
		return unanswered(e)
	case e.Kind == model.EventAgreedAsked:
		return agreedAsked(e)
	case e.Undecided != nil && e.Reading != "":
		return s + decisionThenText(e)
	case e.Undecided != nil: // the decision is said first
	case e.Reading == model.TextUnread:
		return s + "needs its text read before anybody gets it: start_review with kind task"
	case e.Reading == model.TextBeingRead:
		return s + "waits for the review of its text: do not hand it out yet"
	}
	switch e.Kind {
	case model.EventReady:
		if s += "can be started now"; !e.FreeAfter.IsZero() {
			s += " (a review sent it back: iamhero gives it to a free session)"
		}
		if e.Undecided == nil {
			return s
		}
	case model.EventReview:
		s += "was handed over for review"
	case model.EventBack:
		if s += "came back from review"; e.OnHold {
			s += whose(e)
		}
	case model.EventMoved:
		s += "was moved to in progress"
	case model.EventClosed:
		return s + "was closed (" + e.Status + ")"
	case model.EventVerdict:
		s += "got a review verdict: " + e.Detail + rounds(e) + whose(e)
	case model.EventAnswer:
		s += "has an answer of the owner to question " + e.Detail
	case model.EventPosition:
		if u := e.Undecided; u != nil {
			return s + "has a decision of " + u.By + " in comment " + u.CommentID + " that waits for an answer of " + u.Waits + ": ask for it in this run, and start no review of " + e.TaskKey + " before the answer"
		}
		s += "has an answer to a decision in its comments: settle it as the rules say"
	case model.EventCommand:
		s += "has a command of the owner in its comments"
	case model.EventUntaken:
		s += "was not taken in time by session " + session
	case model.EventDeclined:
		if e.Quiet {
			s += "can be started: session " + session + " went silent: the message reached it, and it showed no activity for 15 minutes and did not claim it. Give it nothing until it shows activity"
			break
		}
		s += "can be started: session " + session + " declined it: it saw the assignment, stopped for 10 minutes and did not claim it. "
		if e.Detail == "" {
			s += "It wrote no comment on the task"
		} else {
			s += "Its last comment on the task is " + e.Detail + ": read there why"
		}
	case model.EventNoVerdict:
		if s += "got no review verdict in time"; e.Detail != "" {
			s = e.TaskKey + " lost its review, which ended without a verdict ('" + e.Detail + "'): start it again unless one goes on"
		}
	case model.EventRead:
		if e.Detail == taskmodel.ReadingBack {
			s += "has a review of its text that sent it back: iamhero gives the step to settle it to a free session, or you do with assign_task; the changed text is read again by itself"
		} else {
			s += "has its text reviewed, outcome ready"
		}
	case model.EventUnread:
		s += "got no answer to the review of its text: start it again"
	case model.EventReadable:
		s += "waits for a review of its text, and a reader is there now: start it"
	case model.EventStuck:
		s += "may be stuck: session " + session + " went silent"
	case model.EventRunOver:
		s += "has no live run any more, the one you started is over"
	case model.EventIdle:
		return "session " + session + " is free"
	case model.EventAsks:
		return "session " + session + " asks for work (" + strconv.Itoa(e.Slots) + ")"
	case model.EventReviewer:
		if u := e.Undecided; u != nil {
			return "session " + session + ", which reviews, is free, and a decision on " + e.TaskKey + " waits for an answer of " + u.Waits
		}
		return "session " + session + ", which reviews, is free, and " + e.TaskKey + " waits for a review" + heads(e)
	case model.EventMessage:
		if e.SessionID == "" {
			return "you got message " + e.Detail + ", which names no sender"
		}
		return "session " + session + " sent you message " + e.Detail
	case model.EventGone:
		return "session " + session + " was closed"
	case model.EventFailed:
		return failed(e)
	case model.EventMerged, model.EventConflict, model.EventPullFailed, model.EventNotMerged:
		s += pull(e)
	case model.EventUnreviewed:
		if s += "is in review and nobody reviews it"; e.ReportOnly {
			s += ": its hand-over has no commit, start a report review (start_review with no sha)"
		} else if e.NoCommit {
			s += ": its hand-over has no commit, so no review starts by itself"
		}
	case model.EventUnclosed:
		if e.Detail == "" {
			s += "has its ok, waits for nothing and is not closed"
		} else {
			s += "has its ok and is not closed. " + e.Detail
		}
	case model.EventUnclaimed:
		s += "was handed to session " + session + ", which is free and did not take it"
	case model.EventNobody:
		if s += "can be worked on and nobody does"; e.SessionID != "" {
			s += ", session " + session + " had it last: assign it there when it can take it, else to a free one"
		}
	case model.EventParked:
		s += "is held by a claim that only waits, and iamhero could not release it: "
		if e.SessionID == "" {
			s += "nobody can tell which session holds it. Read get_task, and ask the owner to release it when nobody goes on with it"
		} else {
			s += "session " + session + ", its holder, works on another task. Ask that session to release it"
		}
	case model.EventHoldsMain:
		return strings.TrimSpace(e.TaskKey+" holds main at commit "+e.SHA) + " (" + e.Detail + ") and nobody works on it"
	default:
		s += string(e.Kind)
	}
	if e.Status != "" {
		s += " (now " + e.Status + ")"
	}
	if u := e.Undecided; u != nil {
		s += ", but its decision in comment " + u.CommentID + " comes first: it waits for an answer of " + u.Waits
		return s // the review comes after the answer
	}
	return s + heads(e)
}

// heads names what to review in full: start_review refuses a shorter commit.
func heads(e *model.Event) string {
	lost := ""
	if e.Kind == model.EventNoVerdict && gitsha.Full(e.SHA) {
		lost = ", the review was of commit " + e.SHA
	}
	var names []string
	for _, h := range e.Heads {
		name := h.SHA
		if model.Plain(h.Pull) != "" {
			name += " (pull request " + h.Pull + ")"
		}
		if h.SHA != e.SHA {
			names = append(names, name)
		}
	}
	switch {
	case len(names) == 0:
		return lost
	case lost != "":
		return lost + ", its open work is at the head " + strings.Join(names, " and ")
	default:
		return ", at the head " + strings.Join(names, " and ")
	}
}
