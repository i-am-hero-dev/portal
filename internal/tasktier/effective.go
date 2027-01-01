package tasktier

import "slices"

// Where the effective tier comes from.
const (
	FromOwner     = "owner"
	FromActual    = "actual"
	FromPredicted = "predicted"
	FromNone      = "none"
	// FromUnmatched: the guess was not borne out by any path (see Tier.Unmatched).
	FromUnmatched = "unmatched"
)

// Unknown is the list-filter value for tasks whose tier is not known for
// gating (see Effective.Matches).
const Unknown = "unknown"

// Flags are the combined flags of the effective tier. For a set of several
// tiers they combine strictly: automerge only if every tier allows it,
// person_check and split if any one asks. A split tier forbids automerge.
type Flags struct {
	Automerge   bool `json:"automerge"`
	PersonCheck bool `json:"person_check"`
	Split       bool `json:"split"`
}

// Effective is the one answer to "which tier does this task have", shared by
// the task page, list filters, get_task and auto-merge, so they cannot
// disagree.
type Effective struct {
	// Applies is false when the project has no confirmed repo: the values stay
	// stored, but nothing is shown as in force and nothing is gated.
	Applies bool `json:"applies"`
	// Names are the tiers shown, from the source in From.
	Names []string `json:"names"`
	From  string   `json:"from"`
	// Known: the tier can be trusted for gating. False for a pending or
	// unavailable actual, for a name that is not in the active set, and when
	// there is no tier at all. A gate holds on unknown.
	Known bool `json:"known"`
	// NotInSet lists shown names the active set no longer has; such a name
	// counts as no tier.
	NotInSet []string `json:"not_in_set,omitempty"`
	// Flags are meaningful only when Known.
	Flags Flags `json:"flags"`
	// Checks are what the tiers ask for before a merge, see Tier.Checks. Only when Known.
	Checks []string `json:"checks,omitempty"`
	// Tests is what to run before a hand-over (see testsOf). Unlike the flags
	// it is there before the diff is read: that is when an agent needs it.
	Tests *string `json:"tests,omitempty"`
	// TestsRules: one of the tiers names no tests or left the set, so the
	// project's own rules hold next to Tests.
	TestsRules bool `json:"tests_rules,omitempty"`
	// Mismatch: the actual set is complete and differs from the predicted
	// name. Information only, it blocks nothing.
	Mismatch bool `json:"mismatch"`
}

// Matches is the list-filter test, shared by the web lists and list_tasks so
// both answer alike. A name matches a task whose effective names contain it
// (a pending or unavailable task matches by its predicted name too, although
// it is unknown for gating). "unknown" matches a task whose tier is not known
// for gating: no tier, no repo, a pending or unavailable actual, or a name the
// set no longer has.
func (e Effective) Matches(name string) bool {
	if name == Unknown {
		return !e.Known || len(e.Names) == 0
	}
	return e.Applies && slices.Contains(e.Names, name)
}

// Resolve computes the effective tier of v under set. hasRepo says the task's
// project has a confirmed repo.
//
// The rule, in order: the owner's value; a complete non-empty actual set; else
// the predicted name, or the `unmatched` tier of the predicted one (see Tier). A pending or
// unavailable actual shows the predicted name
// but is unknown for gating, because falling back to the prediction there
// would be a silent downgrade: only a complete, empty diff may fall back.
func Resolve(v *Values, set Set, hasRepo bool) Effective {
	e := Effective{Applies: hasRepo, Names: []string{}, From: FromNone}
	if v == nil || !hasRepo {
		return e
	}
	state := v.Actual.StateOrPending()
	onlyPredicted := len(v.Actual.Names) == 1 && v.Actual.Names[0] == v.Predicted
	e.Mismatch = state == StateComplete && v.Predicted != "" && len(v.Actual.Names) > 0 && !onlyPredicted
	trusted := true
	switch {
	case v.Owner != "":
		e.Names, e.From = []string{v.Owner}, FromOwner
	case state == StateComplete && len(v.Actual.Names) > 0:
		e.Names, e.From = slices.Clone(v.Actual.Names), FromActual
	default:
		if v.Predicted != "" {
			e.Names, e.From = []string{v.Predicted}, FromPredicted
		}
		if to, ok := unmatchedFallback(v, set); ok {
			e.Names, e.From = []string{to}, FromUnmatched
		}
		// Only a complete (empty) diff or a task without code may rely on the
		// prediction; a diff not read yet or not readable is unknown.
		trusted = state == StateComplete || state == StateNotApplicable
	}
	tiers := make([]Tier, 0, len(e.Names))
	for _, n := range e.Names {
		t, ok := set.Find(n)
		if !ok {
			e.NotInSet = append(e.NotInSet, n)
			continue
		}
		tiers = append(tiers, t)
	}
	e.Tests, e.TestsRules = testsOf(append(tiers, make([]Tier, len(e.NotInSet))...), set) // a name that left the set says nothing
	e.Known = trusted && len(e.Names) > 0 && len(e.NotInSet) == 0
	if e.Known {
		e.Flags, e.Checks = combine(tiers), set.ChecksOf(e.Names)
	}
	return e
}

// combine merges the flags of several tiers (see Flags).
func combine(tiers []Tier) Flags {
	f := Flags{Automerge: len(tiers) > 0}
	for _, t := range tiers {
		f.Automerge = f.Automerge && t.Automerge
		f.PersonCheck = f.PersonCheck || t.PersonCheck
		f.Split = f.Split || t.Split
	}
	if f.Split {
		f.Automerge = false
	}
	return f
}
