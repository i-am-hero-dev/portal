package release

import (
	"cmp"
	"slices"
	"strings"
)

// StandingBack is a "back" on the commit head that a later ok would overrule, though that
// ok does not answer it (model.Reviewer.Answers). Give it all verdicts: also an ok that
// cannot merge the head answers the back of its reviewer.
func StandingBack(taskKey, head string, verdicts []Verdict) *Block {
	for i := range verdicts {
		back := &verdicts[i]
		at := strings.ToLower(cmp.Or(back.SHA, back.TakesBack))
		if back.TaskKey != taskKey || back.OK || back.Late || at == "" || !strings.HasPrefix(head, at) {
			continue
		}
		later := func(ok Verdict) bool { return ok.TaskKey == taskKey && ok.AcceptsHead(head) && ok.At.After(back.At) } //nolint:gocritic // a few
		answers := func(ok Verdict) bool { return later(ok) && ok.By.Answers(back.By) }                                 //nolint:gocritic // a few
		if slices.ContainsFunc(verdicts, later) && !slices.ContainsFunc(verdicts, answers) {
			return &Block{Reason: ReasonBack, Detail: "a review of " + taskKey + " sent this commit back at " + utcMinute(back.At) + whoGave(back) +
				", and no ok since answers it: push a commit"}
		}
	}
	return nil
}

// whoGave says who sent the commit back, as far as it is known.
func whoGave(v *Verdict) string {
	if v.By.Person {
		return " (a person)"
	}
	if _, session, ok := strings.Cut(v.By.ID, "#"); ok {
		return " (session " + session + ")"
	}
	return " (a hosted run or an unnamed reviewer)"
}
