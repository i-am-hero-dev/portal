package tasktier

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

// keyTests is the key of a tier's test command.
const keyTests = "tests"

// keyTestsCover is the key that names the tiers whose tests the command runs too.
const keyTestsCover = "tests_cover"

// maxTestsLen bounds the command: it stands in an agent's prompt.
const maxTestsLen = 200

// testsCommand reads the tests key. A key without a value is refused: it could
// mean "none" or "not decided yet", and the two are not the same.
func testsCommand(n *yaml.Node, issues *[]Issue) *string {
	if n.Kind == yaml.ScalarNode && n.Tag == "!!null" {
		*issues = append(*issues, Issue{Line: n.Line, Key: keyTests, Message: `has no value: write the command, "" for no tests, or leave the key out`})
		return nil
	}
	cmd := strings.TrimSpace(scalar(n, keyTests, issues))
	return &cmd
}

// validateTests says what is wrong with a command, "" when nothing is.
func validateTests(cmd *string) string {
	switch {
	case cmd == nil:
		return ""
	case len(*cmd) > maxTestsLen:
		return fmt.Sprintf("the command is longer than %d bytes: put it into a script or a make target", maxTestsLen)
	case strings.ContainsFunc(*cmd, func(r rune) bool { return r == '`' || r == '#' || unicode.IsControl(r) }):
		return "must be one line without backticks and #: put a longer command into a script or a make target"
	}
	return ""
}

// names reads the tests_cover key.
func names(n *yaml.Node, key string, issues *[]Issue) []string {
	if n.Kind != yaml.SequenceNode {
		*issues = append(*issues, Issue{Line: n.Line, Key: key, Message: "must be a list of tier names"})
		return nil
	}
	var out []string
	for _, e := range n.Content {
		out = append(out, scalar(e, key, issues))
	}
	return out
}

// checkCover refuses a tests_cover that can mean nothing: without a command of
// its own, or with a name that is no other tier of the set.
func checkCover(s Set, lines []pos) []Issue {
	var out []Issue
	for i := range s {
		t, line := &s[i], 0
		if i < len(lines) {
			line = lines[i].testsCover
		}
		if len(t.TestsCover) > 0 && (t.Tests == nil || *t.Tests == "") {
			out = append(out, Issue{Line: line, Key: keyTestsCover, Message: "needs a command in tests: it says what that command runs too"})
		}
		for _, name := range t.TestsCover {
			if _, ok := s.Find(name); !ok || name == t.Name {
				out = append(out, Issue{Line: line, Key: keyTestsCover, Message: `"` + name + `" is no other tier of this set`})
			}
		}
	}
	return out
}

// testsOf is what to run for a change of all these tiers of the set: the command
// of every tier, without those that the command of another one covers
// (tests_cover). Code cannot tell by itself which of two commands runs more.
//
// rules says that a tier among them names no tests: then the project's own rules
// hold next to the command. A nil command leaves only them.
func testsOf(tiers []Tier, set Set) (cmd *string, rules bool) {
	var cmds []string // every different command
	for i := range tiers {
		switch c := tiers[i].Tests; {
		case c == nil:
			rules = true
		case *c != "" && !slices.Contains(cmds, *c):
			cmds = append(cmds, *c)
		}
	}
	runs := make(map[string][]string, len(cmds))
	for _, c := range cmds {
		runs[c] = coveredBy(c, tiers, set)
	}
	// One by one, so commands that cover each other leave one. What a dropped
	// command covers is covered by those that stay, so the order does not matter.
	for i := 0; i < len(cmds); {
		if rest := slices.Delete(slices.Clone(cmds), i, i+1); needless(cmds[i], rest, tiers, runs) {
			cmds = rest
			continue
		}
		i++
	}
	if len(tiers) == 0 || len(cmds) == 0 && rules {
		return nil, false
	}
	if len(cmds) > 1 { // each in a shell of its own: "a; b" keeps its meaning
		for i := range cmds {
			cmds[i] = "(" + cmds[i] + ")"
		}
	}
	all := strings.Join(cmds, " && ")
	return &all, rules
}

// coveredBy are the names of the tiers whose tests the command runs too: those in
// the tests_cover of the changed tiers that name it, those that these cover, and
// so on, also through a tier of the set that the change does not touch.
func coveredBy(cmd string, tiers []Tier, set Set) []string {
	var out []string
	for i := range tiers {
		if tiers[i].Tests != nil && *tiers[i].Tests == cmd {
			out = append(out, tiers[i].TestsCover...)
		}
	}
	for i := 0; i < len(out); i++ { // out grows while it is read
		t, _ := set.Find(out[i])
		for _, name := range t.TestsCover {
			if !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	return out
}

// needless: every changed tier with this command is covered by one of the others.
func needless(cmd string, others []string, tiers []Tier, runs map[string][]string) bool {
	for i := range tiers {
		if t := &tiers[i]; t.Tests != nil && *t.Tests == cmd &&
			!slices.ContainsFunc(others, func(o string) bool { return slices.Contains(runs[o], t.Name) }) {
			return false
		}
	}
	return true
}

// Who runs the tests of a change that an auto run made. The runner gives it to
// the verify commands of the project as $IAMHERO_TIER_TESTS.
const (
	// TestsNone: the tier needs no tests.
	TestsNone = "none"
	// TestsCommand: the agent runs the tier's own command.
	TestsCommand = "command"
	// TestsByProject: the tier does not say, or not for all of the change.
	TestsByProject = ""
)

// TestsScope is which of these holds.
func (e *Effective) TestsScope() string {
	switch {
	case e.Tests == nil || e.TestsRules:
		return TestsByProject
	case *e.Tests == "":
		return TestsNone
	}
	return TestsCommand
}
