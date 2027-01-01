package codexrollout

import "time"

// Thread is what one session used so far, and how its last turn stands.
type Thread struct {
	Requests []Entry
	// Over: the last turn of the session's own thread and of each subagent has
	// ended, so every one of their requests is in Requests. Aborted: one of them
	// was stopped before it was done; a request that was cut off left no numbers.
	Over, Aborted bool
	// Turns is how many turns the session's own thread has started.
	Turns int
	// Ended: the last turn of the session's own thread has ended, whatever its subagents do.
	// Answer is what it ended with, "" when it was stopped or failed.
	Ended  bool
	Answer string
	// UsedUpUntil is the reset of the login's used-up limit window, as the newest
	// answer reported it; zero = none is used up.
	UsedUpUntil time.Time
}

// Thread reads one session. Codex reports the end of a turn a moment before its
// files may say so: a caller that needs the whole turn reads again until Over.
func (r *Reader) Thread(id string) (Thread, error) {
	all, err := r.Read([]string{id})
	if err != nil {
		return Thread{}, err
	}
	out := Thread{Requests: all[id]}
	ended, running, told := false, false, ""
	for _, t := range r.open[id] {
		state := t.usage.turn
		ended = ended || !t.child && state >= turnDone
		running = running || state == turnRuns
		out.Aborted = out.Aborted || state == turnAborted
		if !t.child {
			out.Turns += t.usage.turns
			out.Ended, out.Answer = state >= turnDone, t.usage.said
		}
		if t.usage.limitsAt > told {
			told, out.UsedUpUntil = t.usage.limitsAt, t.usage.usedUp
		}
	}
	out.Over = ended && !running
	return out, nil
}
