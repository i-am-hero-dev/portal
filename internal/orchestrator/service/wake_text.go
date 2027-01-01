package service

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"iamhero.dev/internal/orchestrator/model"
)

// What the lists of the first message may take. A session id can have 128
// bytes, so a number of lines alone does not keep the message under the size up
// to which the page of the session shows it whole.
const (
	maxNamed    = 60   // lines of one list
	maxWakeText = 3200 // bytes of what stands still and the events, together
	maxMoveText = 900  // bytes of the tasks to move
	// bytes of the tasks that nobody has: the first ones are what a run needs
	maxNobodyText = 310
	// more lines than maxNobodyText has room for
	maxNamedNobody = 30
)

// fitting is how many of the lines, from the first, stay within size bytes.
func fitting(lines []string, size int) int {
	for i, l := range lines {
		if size -= len(l) + len("; "); size < 0 || i == maxNamed {
			return i
		}
	}
	return len(lines)
}

// plainID is a session id that can stand in the message: clients choose theirs,
// and it must not be able to say anything else to the run.
var plainID = regexp.MustCompile(`^[A-Za-z0-9_.:-]+$`)

func plainSession(id string) string {
	if !plainID.MatchString(id) {
		return "of another name"
	}
	return id
}

// wakeUp is why a run starts: events, a step of the owner, or else the heartbeat.
type wakeUp struct {
	events    []model.Event
	stuck     []model.Event // what the check of the heartbeat found
	closable  []string      // tasks that have their ok and wait for nothing
	step      model.EventKind
	heartbeat time.Duration
	goal      string
	// unreviewed are the tasks that wait for a review which only the run starts, free the
	// sessions that can take a task.
	unreviewed map[string]bool
	free       []string
	full       bool // there are sessions for tasks, and none is free
	mail       post // the messages, which follow the text
	// unlisted are the unanswered comments that text had no room for: the run was not told.
	unlisted []string
	unnamed  []string // the same for tasks in review, by key
}

// queueUp is said when tasks can be started and no session is free: a run that finds them
// all busy tends to leave the tasks where they are.
const queueUp = "no session for tasks is free: assign the tasks that can be started, and that no session which asks for work gets, to the one that is free first, with a longer `ttl_minutes`, by \"What goes first\" and within the limit, down to the last of the goal or that holds main"

// queues: more tasks can be started than the sessions that ask have room for. A back, which
// has FreeAfter, waits behind nobody's work.
func (w *wakeUp) queues() bool {
	ready := 0
	for i := range w.events {
		switch e := &w.events[i]; {
		case e.Kind == model.EventReady && e.Unheld && e.Undecided == nil && e.Reading == "" && e.FreeAfter.IsZero():
			ready++
		case e.Kind == model.EventAsks:
			ready -= e.Slots
		}
	}
	return w.full && ready > 0
}

// split returns the sessions with room for work apart, those that ask for it and those that
// became free: they are always said, because each is told once.
func (w *wakeUp) split() (room, others []model.Event) {
	for i := range w.events {
		if k := w.events[i].Kind; k == model.EventAsks || k == model.EventIdle {
			room = append(room, w.events[i])
		} else {
			others = append(others, w.events[i])
		}
	}
	return room, others
}

// asks: a new task or a hand-over that nobody but the run brings on its way.
func (w *wakeUp) asks(e *model.Event) bool {
	switch e.Kind {
	case model.EventReady:
		if e.Reading == model.TextUnread {
			return e.Undecided == nil // the run starts the reading, whoever is free
		}
		return e.Unheld && e.Undecided == nil && e.Reading == "" && len(w.free) > 0
	case model.EventReview:
		return w.unreviewed[e.TaskKey]
	}
	return false
}

// silent: nothing in it needs a run now.
func (w *wakeUp) silent() bool {
	return w.step == "" && !slices.ContainsFunc(w.events, func(e model.Event) bool { return !e.Silent(w.goal) })
}

// text is what the first message says about it: keys and ids only, the run
// reads the rest itself. told are the free backs among them.
func (w *wakeUp) text() (text string, told []model.Told) {
	var lines []string
	room := maxWakeText
	if w.mail.block != "" {
		room -= len(quoted(w.mail.block))
	}
	switch w.step {
	case model.EventOn:
		lines = append(lines, "the owner turned you on")
	case model.EventGoal:
		lines = append(lines, "the owner gave you another goal")
	case model.EventResumed:
		lines = append(lines, "the owner ended the pause; below is what happened before and is still open")
	}
	if w.silent() {
		lines = append(lines, fmt.Sprintf("the heartbeat: no run for %d minutes and no event that needs you. What follows stands still: each task gets a step now or its line `KEY: reason` in the WAL entry", int(w.heartbeat.Minutes())))
		still := linesOf(w.stuck)
		n := fitting(still, room)
		lines = append(lines, still[:n]...)
		w.leaveOut(w.stuck[n:])
		room -= len(strings.Join(still[:n], "; "))
		if n < len(still) {
			lines = append(lines, fmt.Sprintf("%d more are not listed: read work_in_flight and the open tasks", len(still)-n))
		}
	}
	if len(w.closable) > 0 {
		lines = append(lines, "close first, they have their ok and wait for nothing: "+strings.Join(w.closable, ", "))
		room -= len(lines[len(lines)-1])
	}
	if w.queues() {
		lines = append(lines, queueUp)
		room -= len(queueUp)
	}
	seats, others := w.split()
	for _, l := range linesOf(seats) {
		lines = append(lines, l)
		room -= len(l) + len("; ")
	}
	// Of the other events the newest stay.
	events := linesOf(withDetails(others, room))
	slices.Reverse(events)
	n := fitting(events, room)
	if n < len(events) {
		lines = append(lines, fmt.Sprintf("%d older events are not listed: read work_in_flight and the open tasks", len(events)-n))
	}
	events = events[:n]
	w.leaveOut(others[:len(others)-n])
	slices.Reverse(events)
	for _, e := range others[len(others)-n:] { //nolint:gocritic // a few
		if e.Kind == model.EventReady && !e.FreeAfter.IsZero() && e.Unheld && e.Undecided == nil {
			told = append(told, model.Told{TaskKey: e.TaskKey, After: e.FreeAfter})
		}
	}
	return strings.Join(append(lines, events...), "; "), told
}

func linesOf(events []model.Event) []string {
	out := make([]string, 0, len(events))
	for i := range events {
		out = append(out, line(&events[i]))
	}
	return out
}

// decisionThenText is for a task that waits for two things: the decision, then its text.
func decisionThenText(e *model.Event) string {
	text := "its text needs a review before anybody gets it: start_review with kind task"
	if e.Reading == model.TextBeingRead {
		text = "it waits for the review of its text: do not hand it out yet"
	}
	return "has a decision in comment " + e.Undecided.CommentID + " that comes first: it waits for an answer of " + e.Undecided.Waits +
		". After the answer: " + text
}

// mergeText is what the message to the session that merges has to say: GitHub does not
// know the reviews, the tier and the holds.
func mergeText(e *model.Event) string {
	return "The text says: right before the merge read get_task and list_open_prs; squash-merge only while its head is " + e.SHA + ", the ok of that head and its checks stand and no hold is on it, of the pull request or of its tier"
}
