package views

import (
	"strconv"
	"strings"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/tasktier"
)

// reactionsExample is the example in the help sheet; a test parses it.
const reactionsExample = `  - name: "contract"
    describe: Changes the public API.
    reactions:
      - review: security
        holds: merge
      - review: codex`

// testsExample is the line for a tier's tests in the help sheet; a test parses it.
const testsExample = `    tests: npm test -- --changed`

// reviewsText lists the reviews a tier asks for, one per kind with the
// strictest hold, as a hand-over starts them: "security: merging waits · codex:
// advisory". A tier's hold counts only with the project's tier gates on. It
// speaks of the tier alone: a project can also have every hand-over checked.
func reviewsText(rs []tasktier.Reaction, gates bool) string {
	var kinds []string
	strictest := map[string]string{}
	holds := false
	for _, r := range rs {
		if had, ok := strictest[r.Review]; ok {
			strictest[r.Review] = reaction.Strictest(had, r.Holds)
		} else {
			kinds = append(kinds, r.Review)
			strictest[r.Review] = r.Holds
		}
		holds = holds || r.Holds != tasktier.HoldsNone
	}
	out := make([]string, len(kinds))
	for i, k := range kinds {
		out[i] = k + ": " + holdsText(strictest[k])
	}
	text := strings.Join(out, " · ")
	if holds && !gates {
		text += " (tier gates are off: the tier holds nothing)"
	}
	return text
}

func holdsText(holds string) string {
	switch holds {
	case tasktier.HoldsMerge:
		return "merging waits"
	case tasktier.HoldsClose:
		return "closing waits"
	case tasktier.HoldsBoth:
		return "merging and closing wait"
	default:
		return "advisory"
	}
}

// Summary is the check line of a valid set: what it has and its version, so an
// edit that changes the set is seen before and after Save.
func (v CheckView) Summary() string {
	s := "✓ valid · " + count(v.Tiers, "tier")
	if v.Reviews > 0 {
		s += " · " + count(v.Reviews, "review")
	}
	return s + " · version " + v.Version
}

// count says "1 tier" or "2 tiers".
func count(n int, word string) string {
	if n != 1 {
		word += "s"
	}
	return strconv.Itoa(n) + " " + word
}
