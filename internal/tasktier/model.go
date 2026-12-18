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
	// Split: the work must be split into subtasks; forbids auto-merge.
	Split bool `json:"split" bson:"split"`
	// Automerge: a PR of this tier may merge without a person.
	Automerge bool `json:"automerge" bson:"automerge"`
	// PersonCheck: only a person may close a task of this tier.
	PersonCheck bool `json:"person_check" bson:"personCheck"`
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
