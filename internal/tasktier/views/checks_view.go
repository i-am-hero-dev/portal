package views

import (
	"slices"
	"strings"

	"iamhero.dev/internal/tasktier"
)

// checksExample is the example in the help sheet; a test parses it.
const checksExample = `  - name: "runtime"
    checks: [scenarios]`

// checksText says what a tier asks for before a merge.
func checksText(checks []string, gates bool) string {
	var out []string
	if slices.Contains(checks, tasktier.CheckScenarios) {
		out = append(out, "every scenario that can be tested before the merge has passed, or you accepted it")
	}
	text := strings.Join(out, " · ")
	if !gates {
		text += " (tier gates are off: the tier holds nothing)"
	}
	return text
}
