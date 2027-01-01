package automerge

import (
	"fmt"
	"slices"
	"strings"

	"iamhero.dev/internal/delivery/model"
)

// A run that ended before the tests says nothing about them either. scripts/browser-tests.sh
// names the step; its "make css" and "go build" compile the change and are not listed.
var (
	stepsOutside = []string{
		"the start", "waiting for the turn", "start of the containers", "MongoDB answers", "Temporal answers",
		"the object storage answers", "npm ci and the first start of the browsers",
	}
	stepsOfChange = []string{"seed", "the hub starts", "the waiter starts", "login of the test users"}
)

// stepName leaves out the log that the script names after the step.
func stepName(step string) string {
	name, _, _ := strings.Cut(step, " (")
	return name
}

func setupStep(step string) bool {
	return slices.Contains(stepsOutside, stepName(step)) || slices.Contains(stepsOfChange, stepName(step))
}

// forGate is the reason as the task page shows it. The waits of a second run say "cut off" also
// for a broken setup: the workflow compares them by their words, so those stay as they are.
func forGate(reason string) string {
	switch reason {
	case nextRunWait:
		return "a check got no result, and its next run goes on"
	case rerunPutWait:
		return "a check got no result and was started once more just now"
	case rerunWait:
		return "a check got no result, and its second run has not started yet"
	case rerunBusy:
		return "a check got no result, and GitHub cannot start it again yet"
	}
	return reason
}

// ended says how the run of r got no result.
func ended(r *model.Rerun) string {
	if r.Step != "" {
		return "ended before the tests, at this step: " + r.Step
	}
	return "was cut off before it had a result (" + r.Why + ")"
}

// twice is what comes when the second run got no result either. seen is what was asked for
// before, nil when a person started the second run.
func twice(try, seen *model.Rerun) Decision {
	switch {
	case try.Step == "" && seen != nil && seen.Step != "":
		return Decision{Action: ActionBlock, Blocker: true, Reason: fmt.Sprintf("check %s was cut off (%s) in its second run, after the test setup broke in the first. Log: %s. Find out why it does not end, then %s", try.Check, try.Why, try.URL, byHand(try.Label))}
	case try.Step == "":
		return cutTwice(try)
	case slices.Contains(stepsOutside, stepName(try.Step)):
		return Decision{Action: ActionBlock, Blocker: true, Reason: fmt.Sprintf("check %s: %s, and no test ran. Log: %s. Find out why, then %s", try.Check, broke(try, seen), try.URL, byHand(try.Label))}
	}
	return Decision{Action: ActionFail, Check: try.Check, Reason: fmt.Sprintf("check %s failure: %s; hub.log of the run tells whether the change broke it. Log: %s", try.Check, broke(try, seen), try.URL)}
}

// broke says how often the setup broke, which is only twice when the first run is known to.
func broke(try, seen *model.Rerun) string {
	switch {
	case seen == nil:
		return "test setup broke at " + try.Step + " in a second run"
	case seen.Step == "":
		return "test setup broke at " + try.Step + " in the second run, after the first was cut off"
	}
	return "test setup broke twice at " + try.Step
}
