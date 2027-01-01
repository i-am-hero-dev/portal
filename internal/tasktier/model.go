// Package tasktier holds the task tier sets: which kinds of change a task can
// be, what each kind may do without a person, and which set is in force for a
// project (the user's set, the project's set, or .iamhero/tier.yaml in the
// project's default repo).
//
// It is unrelated to the billing plans in internal/billing, which are also
// called tiers: everything here is named TaskTier-ish or lives in this
// package, so the two never meet in code or UI.
//
// This file: the plain data types. Parsing is in parse.go, the built-in list
// in builtin.go, the level resolver in resolver.go.
package tasktier

import "strconv"

// Tier is one kind of change.
type Tier struct {
	// Name is the tier's id inside a set: "1", "security_fix". Always a
	// string, so a file may write 1 or "1".
	Name string `json:"name" bson:"name"`
	// Describe is the text the predictor reads to pick this tier.
	Describe string `json:"describe" bson:"describe"`
	// Paths are doublestar globs relative to the repo root. A changed file
	// that matches one of them counts as this tier. Empty = no path rule.
	Paths []string `json:"paths,omitempty" bson:"paths,omitempty"`
	// WholeDiff: the paths count only when every changed file matches them. Left out of
	// the JSON when false, so the version of a set without it stays the same.
	WholeDiff bool `json:"whole_diff,omitempty" bson:"wholeDiff,omitempty"`
	// Unmatched names the tier of a task that was only guessed to be this one, when its
	// diff was read in full and hit no paths. Empty: the guess stands.
	Unmatched string `json:"unmatched,omitempty" bson:"unmatched,omitempty"`
	// Split: the work must be split into subtasks; forbids auto-merge.
	Split bool `json:"split" bson:"split"`
	// Automerge: a PR of this tier may merge without a person.
	Automerge bool `json:"automerge" bson:"automerge"`
	// PersonCheck: only a person may close a task of this tier.
	PersonCheck bool `json:"person_check" bson:"personCheck"`
	// NoArchitect: a task of this tier is handed out without the review of its
	// text. Named by what it switches off, so a set that says nothing asks for
	// the review; left out of the JSON when false, so its version stays the same.
	NoArchitect bool `json:"no_architect,omitempty" bson:"noArchitect,omitempty"`
	// Tests is the command an agent runs before it hands over a change of this
	// tier. Nil: the set says nothing and the project's own rules hold; "": no
	// tests are needed. Left out of the JSON when nil, like Reactions.
	Tests *string `json:"tests,omitempty" bson:"tests,omitempty"`
	// TestsCover names the tiers whose tests this tier's command runs too, so a
	// change of both kinds needs this command only.
	TestsCover []string `json:"tests_cover,omitempty" bson:"testsCover,omitempty"`
	// Reactions are the extra reviews a change of this tier asks for. Left out
	// of the JSON when empty: the version of a set without any stays the same.
	Reactions []Reaction `json:"reactions,omitempty" bson:"reactions,omitempty"`
	// Checks are what a merge of this tier waits for besides the checks of the pull
	// request and its reviews, see CheckScenarios. Left out of the JSON when empty,
	// like Reactions.
	Checks []string `json:"checks,omitempty" bson:"checks,omitempty"`
}

// Set is an ordered list of tiers. The order is the order of the file and of
// the settings form; nothing else depends on it.
type Set []Tier

// Names returns the tier names in order.
func (s Set) Names() []string {
	out := make([]string, 0, len(s))
	for _, t := range s {
		out = append(out, t.Name)
	}
	return out
}

// Find returns the tier called name.
func (s Set) Find(name string) (Tier, bool) {
	for _, t := range s {
		if t.Name == name {
			return t, true
		}
	}
	return Tier{}, false
}

// Clone returns a deep copy, so a caller's edits never reach the original
// (the built-in set is handed out as copies for exactly this reason).
func (s Set) Clone() Set {
	out := make(Set, len(s))
	for i, t := range s {
		t.Paths = append([]string(nil), t.Paths...)
		t.TestsCover = append([]string(nil), t.TestsCover...)
		t.Reactions = append([]Reaction(nil), t.Reactions...)
		t.Checks = append([]string(nil), t.Checks...)
		out[i] = t
	}
	return out
}

// Issue is one problem found while reading a set. Line is 1-based and 0 when
// the set did not come from a text (an edit form); Key names the field.
type Issue struct {
	Line    int    `json:"line,omitempty"`
	Key     string `json:"key,omitempty"`
	Message string `json:"message"`
}

// String renders the issue the way the project page shows it.
func (i Issue) String() string {
	s := i.Message
	if i.Key != "" {
		s = i.Key + ": " + s
	}
	if i.Line > 0 {
		s = "line " + strconv.Itoa(i.Line) + ": " + s
	}
	return s
}

// keyTiers is the one top-level key of a tier file.
const keyTiers = "tiers"
