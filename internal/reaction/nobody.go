package reaction

import (
	"fmt"
	"strings"

	"iamhero.dev/internal/tasktier"
)

// nobodyText is the comment about a review that did not happen.
func nobodyText(r *Record) string {
	var b strings.Builder
	fmt.Fprintf(&b, "No reviewer for %s (%s review): %s.", r.ShortSHA(), r.Review, r.Reason)
	for i := range r.Attempts {
		if a := &r.Attempts[i]; a.Problem != "" {
			by := a.Model
			if a.Session != "" {
				by = "session " + a.Session
			}
			fmt.Fprintf(&b, "\n- %s: %s", by, a.Problem)
		}
	}
	b.WriteString(helpText(r))
	return b.String()
}

// helpText says which review ends what the record holds, by the rules of
// Accepted.answers for the merge and of Gate.answered for the close.
func helpText(r *Record) string {
	if !r.HoldsMerge() && !r.HoldsClose() {
		return ""
	}
	ok, own := "an ok of another review on "+r.ShortSHA(), "an ok"
	switch {
	case r.Review == tasktier.ReviewCodex && !r.AnyModel:
		ok, own = "an ok of Codex, given after this comment, on "+r.ShortSHA(), "an ok of Codex"
	case r.Review == tasktier.ReviewSecurity:
		ok = "an ok of another review, given after this comment, on " + r.ShortSHA()
	}
	out := "\n"
	if r.HoldsMerge() {
		out += "\nMerging it waits for " + ok + "."
	}
	switch {
	case r.HoldsClose() && r.Review == tasktier.ReviewSecurity:
		out += "\nClosing waits for a security review of a new commit, or for a person."
	case r.HoldsClose():
		out += "\nClosing waits for " + ok + "."
	}
	return out + "\nWhen start_review refuses " + r.ShortSHA() + " because it has a verdict already, a new commit has to take its place in " + r.Repo +
		": push it to the same pull request while that is open, else to the branch " + r.ShortSHA() + " is on, and hand it over. " +
		"It needs " + own + " of its own. A commit in another repo does not take its place, and none beside it does while " + r.ShortSHA() +
		" is the last commit of an open pull request."
}
