package testtrain

import (
	"fmt"
	"time"

	"iamhero.dev/internal/runner/model"
)

const (
	// goneAfter is how long a machine may be silent before nobody waits for it any more. A
	// laptop that is closed for the night comes back earlier.
	goneAfter = 16 * time.Hour
	// heldAfter is how long a machine that answers may take no test jobs.
	heldAfter = 2 * time.Hour
)

const noTaker = "none of your computers runs test jobs: set \"testJobs\": true in the iamhero config of one"

// NoTaker says why none of the machines will run a waiting job, "" when one may. Machines
// are those of one person that are not revoked.
func NoTaker(machines []*model.Runner, now time.Time) string {
	var last *model.Runner // the one that answered last
	for _, m := range machines {
		if !m.Status.TestJobs || m.LastSeenAt == nil {
			continue
		}
		if !silent(m, now) && !held(m) {
			return ""
		}
		if last == nil || m.LastSeenAt.After(*last.LastSeenAt) {
			last = m
		}
	}
	// The name comes last: a comment cuts a long reason at its end.
	switch {
	case last == nil:
		return noTaker
	case silent(last, now):
		return fmt.Sprintf("no computer that runs test jobs has answered for %d hours, the last one was %s", int(goneAfter.Hours()), last.Name)
	}
	return fmt.Sprintf("no test job was taken for %d hours, %s: %s", int(heldAfter.Hours()), whyHeld(last.Status.TestsHeld), last.Name)
}

func silent(m *model.Runner, now time.Time) bool { return now.Sub(*m.LastSeenAt) > goneAfter }

// held counts to the last answer: a machine that is asleep holds nothing back.
func held(m *model.Runner) bool {
	since := m.Status.TestsHeldSince
	return since != nil && m.LastSeenAt.Sub(*since) > heldAfter
}

func whyHeld(by string) string {
	switch by {
	case model.HeldByDisk:
		return "the disk of the computer is full"
	case model.HeldByJob:
		return "an earlier one cannot be stopped on the computer"
	case model.HeldByRestart:
		return "the iamhero runner waits for a restart on the computer"
	}
	return "the computer holds them back"
}
