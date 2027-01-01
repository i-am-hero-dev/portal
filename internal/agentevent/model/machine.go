package model

import "time"

// MachineGoneAfter is how long a machine's runner must have been silent, and
// the session with it, before the machine counts as gone. The runner calls
// the hub every 30 s, so ten minutes is a closed laptop or a dead host, not a
// restart. It is still an estimate: the runner process may be down while the
// session lives on, and then the session's own events keep it out of this rule.
const MachineGoneAfter = 10 * time.Minute

// MachineGone reports whether the runner of the session's machine was last
// seen, and the session last heard from, at least MachineGoneAfter ago. A
// runner never seen (zero lastSeen) is unknown, not gone.
func MachineGone(runnerSeen, sessionLastEvent, now time.Time) bool {
	if runnerSeen.IsZero() {
		return false
	}
	return now.Sub(runnerSeen) >= MachineGoneAfter && now.Sub(sessionLastEvent) >= MachineGoneAfter
}
