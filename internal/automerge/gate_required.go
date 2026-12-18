package automerge

import (
	"fmt"
	"strings"
)

// judgeRequired: every required check name must be among the checks of the
// head and have succeeded. It runs after judgeChecks, so by now every check
// that was reported finished successfully; what can still be wrong is a
// required one that never reported (a workflow deleted or skipped by the
// agent's change, or a name nobody makes) or one made by an app that is
// not allowed (HERO-343). Such a PR is blocked, not
// waited on: nothing is still running (HERO-263).
func judgeRequired(f *Facts, checks []Check) (d Decision, bad bool) {
	var missing []string
	for _, name := range f.RequiredChecks {
		ok := false
		for i := range checks {
			if checks[i].Name == name && f.trusts(checks[i].AppID) && checks[i].Status == "completed" && checks[i].Conclusion == "success" {
				ok = true
				break
			}
		}
		if !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return Decision{}, false
	}
	return Decision{Action: ActionBlock, Reason: fmt.Sprintf("required check(s) not reported as success on the head commit: %s", strings.Join(missing, ", "))}, true
}

// firstN is at most n items of list.
func firstN(list []string, n int) []string {
	if len(list) > n {
		return list[:n]
	}
	return list
}

// anyTrusted: at least one check on the head was made by an allowed app, so
// "every check passed" is not satisfied by an app of an attacker alone.
func (f *Facts) anyTrusted(checks []Check) bool {
	for i := range checks {
		if f.trusts(checks[i].AppID) {
			return true
		}
	}
	return false
}
