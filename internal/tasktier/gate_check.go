package tasktier

import (
	"slices"

	"gopkg.in/yaml.v3"
)

// CheckScenarios holds a merge until every acceptance scenario of the task that can be
// proven before the merge has a pass.
const CheckScenarios = "scenarios"

const keyChecks = "checks"

// mergeChecks are the checks a tier may ask for before a merge.
var mergeChecks = []string{CheckScenarios}

// parseChecks reads the checks list of a tier with the line of each entry. Which names are
// allowed is checked later, with the other rules of a set.
func parseChecks(n *yaml.Node, issues *[]Issue) (out []string, lines []int) {
	if n.Kind != yaml.SequenceNode {
		*issues = append(*issues, Issue{Line: n.Line, Key: keyChecks, Message: "must be a list"})
		return nil, nil
	}
	for _, e := range n.Content {
		out, lines = append(out, scalar(e, keyChecks, issues)), append(lines, e.Line)
	}
	return out, lines
}

// checkChecks is the rule list for the checks of one tier. An issue without a line of its
// own gets the line of the tier's name.
func checkChecks(names []string, p pos) []Issue {
	var out []Issue
	for i, name := range names {
		line := p.name
		if i < len(p.checks) {
			line = p.checks[i]
		}
		switch {
		case !slices.Contains(mergeChecks, name):
			out = append(out, Issue{Line: line, Key: keyChecks, Message: notOneOf(name, mergeChecks)})
		case slices.Contains(names[:i], name):
			out = append(out, Issue{Line: line, Key: keyChecks, Message: `"` + name + `" is there twice`})
		}
	}
	return out
}

// ChecksOf are the checks that any of the named tiers asks for before a merge, each once.
func (s Set) ChecksOf(names []string) []string {
	var out []string
	for i := range s {
		if !slices.Contains(names, s[i].Name) {
			continue
		}
		for _, c := range s[i].Checks {
			if !slices.Contains(out, c) {
				out = append(out, c)
			}
		}
	}
	return out
}
