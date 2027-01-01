package service

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/tasktier"
)

const fallbackSentence = "also run the tests of the tier runtime."

func TestRunNote_TheFallbackFollowsThePredictionAndTheOwner(t *testing.T) {
	none := ""
	set := tasktier.Set{
		{Name: "text", Paths: []string{"**/*.md"}, WholeDiff: true, Unmatched: "runtime", Tests: &none},
		{Name: "data", Paths: []string{"db/**"}},
		{Name: "runtime"},
	}
	for name, tc := range map[string]struct {
		values tasktier.Values
		says   bool
	}{
		"predicted":                  {tasktier.Values{Predicted: "text"}, true},
		"an earlier diff had other":  {tasktier.Values{Predicted: "text", Actual: tasktier.Actual{State: tasktier.StateComplete, Names: []string{"data"}}}, true},
		"the owner set the tier":     {tasktier.Values{Predicted: "text", Owner: "text"}, false},
		"the prediction has no rule": {tasktier.Values{Predicted: "data", Actual: tasktier.Actual{State: tasktier.StateComplete, Names: []string{"text"}}}, false},
	} {
		eff := tasktier.Resolve(&tc.values, set, true)
		got := runNote(&eff, set, false, tc.values.Predicted)
		assert.Equal(t, tc.says, strings.Contains(got, fallbackSentence), "%s: %s", name, got)
	}
}

// A set as a project may write it: 54 matching tiers, commands within a tier's limit, and
// another tier with seven paths. The note goes through the cut of the runner itself.
func TestRunNote_TheInstructionsSurviveTheRunnersCut(t *testing.T) {
	for name, tc := range map[string]struct {
		commands int
		says     func(cmds []string) string
	}{
		"the combined command": {2, func(c []string) string { return "`(" + c[1] + ") && (" + c[0] + ")`" }},
		"a command too long":   {3, func([]string) string { return "run the commands in tier.tests of get_task" }},
	} {
		t.Run(name, func(t *testing.T) {
			var cmds []string
			for i := range tc.commands {
				cmds = append(cmds, fmt.Sprintf("make test-%d-%s", i, strings.Repeat("x", 180)))
			}
			set := tasktier.Set{
				{Name: "text", Paths: []string{"**/*.md"}, WholeDiff: true, Unmatched: "runtime"},
				{Name: "data", Paths: []string{"1/**", "2/**", "3/**", "4/**", "5/**", "6/**", "7/**"}},
				{Name: "runtime"},
			}
			for i := range 54 {
				tier := tasktier.Tier{Name: fmt.Sprintf("tier-%027d", i), Paths: []string{"src/**"}}
				if i > 0 { // the first names no tests: the project's rules hold too
					tier.Tests = &cmds[i%len(cmds)]
				}
				set = append(set, tier)
			}
			require.Empty(t, tasktier.Validate(set))
			hit := tasktier.Classify([]string{"src/a.go"}, set)
			values := tasktier.Values{Predicted: "text", Actual: tasktier.Actual{State: tasktier.StateComplete, Names: hit.Names}}
			eff := tasktier.Resolve(&values, set, true)
			require.Len(t, eff.Names, 54)

			got := proto.CutTierNote(runNote(&eff, set, true, values.Predicted))

			for _, want := range []string{"and 48 more (get_task names them)", tc.says(cmds), "project's own rules ask for",
				"compare it with the tiers of get_project", fallbackSentence, "(not all of them: read the full rules in get_project)"} {
				assert.Contains(t, got, want)
			}
		})
	}
}
