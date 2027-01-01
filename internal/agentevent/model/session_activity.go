package model

import (
	"slices"
	"time"
)

// The activity strip of a session: ActivitySlots slots of ActivitySlot each, up
// to now.
const (
	ActivitySlots  = 24
	ActivitySlot   = 5 * time.Minute
	ActivityWindow = ActivitySlots * ActivitySlot
)

// NotWork are the events that say a turn or a session is over, or that it asks
// for the person. An idle Codex or Pi thread repeats Stop every minute.
var NotWork = []string{HookStop, HookSessionEnd, HookNotification, HookSubagentStop}

// CountsAsWork reports whether an event is a mark on the activity strip: a tool
// call or a new turn.
func CountsAsWork(hookEvent string) bool { return !slices.Contains(NotWork, hookEvent) }

// ActivityStart is the beginning of the first slot of the strip.
func ActivityStart(now time.Time) time.Time {
	return now.UTC().Truncate(ActivitySlot).Add(ActivitySlot - ActivityWindow)
}

// ActivityStrip counts the marks of one session in each slot, the oldest first.
type ActivityStrip [ActivitySlots]int

// Add counts n marks at a moment; one outside the strip is left out.
func (a *ActivityStrip) Add(at, start time.Time, n int) {
	d := at.Sub(start)
	if d >= 0 && d < ActivityWindow {
		a[d/ActivitySlot] += n
	}
}

// Busy is the number of slots with a mark.
func (a *ActivityStrip) Busy() int {
	n := 0
	for _, c := range a {
		if c > 0 {
			n++
		}
	}
	return n
}
