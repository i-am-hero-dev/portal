package tasktier

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// MaxFileBytes caps a tier.yaml: a set is a few dozen lines, so a bigger file
// is a mistake (or an attack on the parser) and is refused unread.
const MaxFileBytes = 64 * 1024

// ParseYAML reads a tier file:
//
//	tiers:
//	  - name: "1"          # always a string; an unquoted 1 is read as "1"
//	    describe: A fix.
//	    paths: ["docs/**"]   # optional doublestar globs
//	    whole_diff: true     # optional: only when every changed file matches paths
//	    unmatched: fix       # optional: a guess of this tier that no path bears out
//	    automerge: true      # flags default to false
//	    tests: make test     # optional: what an agent runs before a hand-over
//	    reactions:           # optional extra reviews
//	      - review: codex    # check, security or codex
//	        holds: merge     # none (default), merge, close or both
//	    checks: [scenarios]  # optional: what a merge waits for as well
//
// It returns the set and every issue it found (not just the first), each with
// the line and key. A set with issues must not be used.
func ParseYAML(data []byte) (Set, []Issue) {
	if len(data) > MaxFileBytes {
		return nil, []Issue{{Message: fmt.Sprintf("file is larger than %d KiB", MaxFileBytes/1024)}}
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, []Issue{{Line: yamlErrLine(err), Message: "not valid YAML: " + yamlErrText(err)}}
	}
	if doc.Kind == 0 || len(doc.Content) == 0 {
		return nil, []Issue{{Key: keyTiers, Message: "the file is empty: a set needs at least one tier"}}
	}
	top := doc.Content[0]
	if top.Kind != yaml.MappingNode {
		return nil, []Issue{{Line: top.Line, Message: "the file must be a mapping with a tiers: list"}}
	}
	var (
		set    Set
		lines  []pos
		issues []Issue
		found  bool
	)
	forPairs(top, &issues, func(key string, k, v *yaml.Node) {
		if key != keyTiers {
			issues = append(issues, Issue{Line: k.Line, Key: key, Message: "unknown key (only tiers is allowed here)"})
			return
		}
		found = true
		if v.Kind != yaml.SequenceNode {
			issues = append(issues, Issue{Line: v.Line, Key: keyTiers, Message: "must be a list"})
			return
		}
		for _, item := range v.Content {
			t, p := parseTier(item, &issues)
			set, lines = append(set, t), append(lines, p)
		}
	})
	if !found {
		issues = append(issues, Issue{Key: keyTiers, Message: "missing tiers: list"})
	}
	if len(issues) == 0 {
		issues = check(set, lines)
	}
	if len(issues) > 0 {
		return nil, issues
	}
	return set, nil
}

// parseTier reads one list item. Problems go to issues; the tier read so far
// is still returned so later checks (duplicates) can run on it.
func parseTier(n *yaml.Node, issues *[]Issue) (Tier, pos) {
	var t Tier
	p := pos{name: n.Line}
	if n.Kind != yaml.MappingNode {
		*issues = append(*issues, Issue{Line: n.Line, Key: keyTiers, Message: "each tier must be a mapping with a name"})
		return t, p
	}
	hasName := false
	forPairs(n, issues, func(key string, k, v *yaml.Node) {
		switch key {
		case "name":
			hasName, p.name = true, v.Line
			t.Name = scalar(v, key, issues)
		case "describe":
			t.Describe = scalar(v, key, issues)
		case "paths":
			if v.Kind != yaml.SequenceNode {
				*issues = append(*issues, Issue{Line: v.Line, Key: key, Message: "must be a list of globs"})
				return
			}
			for _, e := range v.Content {
				t.Paths = append(t.Paths, scalar(e, key, issues))
				p.paths = append(p.paths, e.Line)
			}
		case keyWholeDiff:
			p.wholeDiff, t.WholeDiff = v.Line, boolean(v, key, issues)
		case keyUnmatched:
			p.unmatched, t.Unmatched = v.Line, scalar(v, key, issues)
			if v.Tag == "!!null" {
				*issues = append(*issues, Issue{Line: v.Line, Key: key, Message: "name a tier of the set, or leave the key out"})
			}
		case "split":
			t.Split = boolean(v, key, issues)
		case "automerge":
			t.Automerge = boolean(v, key, issues)
		case "person_check":
			t.PersonCheck = boolean(v, key, issues)
		case "no_architect":
			t.NoArchitect = boolean(v, key, issues)
		case keyTests:
			p.tests, t.Tests = v.Line, testsCommand(v, issues)
		case keyTestsCover:
			p.testsCover, t.TestsCover = v.Line, names(v, key, issues)
		case keyReactions:
			t.Reactions, p.reactions = parseReactions(v, issues)
		case keyChecks:
			t.Checks, p.checks = parseChecks(v, issues)
		default:
			*issues = append(*issues, Issue{Line: k.Line, Key: key, Message: "unknown key (allowed: name, describe, paths, whole_diff, unmatched, split, automerge, person_check, no_architect, tests, tests_cover, reactions, checks)"})
		}
	})
	if !hasName {
		*issues = append(*issues, Issue{Line: n.Line, Key: "name", Message: "missing name"})
	}
	return t, p
}

// forPairs walks a mapping's key/value pairs and reports a repeated key,
// which yaml.v3 would otherwise silently take the last of.
func forPairs(m *yaml.Node, issues *[]Issue, fn func(key string, k, v *yaml.Node)) {
	seen := map[string]bool{}
	for i := 0; i+1 < len(m.Content); i += 2 {
		k, v := m.Content[i], m.Content[i+1]
		if seen[k.Value] {
			*issues = append(*issues, Issue{Line: k.Line, Key: k.Value, Message: "key given twice"})
			continue
		}
		seen[k.Value] = true
		fn(k.Value, k, v)
	}
}

// scalar returns a scalar's text whatever its YAML type, so name: 1 is "1".
func scalar(n *yaml.Node, key string, issues *[]Issue) string {
	if n.Kind != yaml.ScalarNode {
		*issues = append(*issues, Issue{Line: n.Line, Key: key, Message: "must be a plain value"})
		return ""
	}
	return n.Value
}

// boolean reads true/false only: "yes" or 1 would be a silent guess for a
// flag that lets a PR merge without a person.
func boolean(n *yaml.Node, key string, issues *[]Issue) bool {
	if n.Kind != yaml.ScalarNode || n.Tag != "!!bool" {
		*issues = append(*issues, Issue{Line: n.Line, Key: key, Message: "must be true or false"})
		return false
	}
	// The tag alone admits any text after an explicit !!bool, and True is as true as true.
	switch n.Value {
	case "true", "True", "TRUE":
		return true
	case "false", "False", "FALSE":
		return false
	}
	*issues = append(*issues, Issue{Line: n.Line, Key: key, Message: "must be true or false"})
	return false
}

func yamlErrText(err error) string {
	return strings.TrimPrefix(err.Error(), "yaml: ")
}

// yamlErrLine pulls "line N" out of a yaml.v3 syntax error, 0 when absent.
func yamlErrLine(err error) int {
	var n int
	if _, e := fmt.Sscanf(strings.TrimPrefix(err.Error(), "yaml: "), "line %d:", &n); e != nil {
		return 0
	}
	return n
}
