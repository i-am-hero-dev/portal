package tasktier

// BeforeWork is the tier of a task that nobody has worked on yet, and whether
// its text needs the architect's review before it is handed out. Resolve is for
// the check after the work: it trusts no prediction until a diff was read.
type BeforeWork struct {
	// Name is the tier, "" when the task has none that counts.
	Name string `json:"name,omitempty"`
	// From is FromOwner, FromPredicted or FromNone.
	From string `json:"from"`
	// NoArchitect: the tier lets the task go out without the review.
	NoArchitect bool `json:"no_architect"`
}

// TierBeforeWork is the owner's tier, else the predicted one, each only when the
// active set has it. A task without a tier needs the review. An owner's tier
// that left the set does not fall back to the guess it overruled. The correction of a
// reader names the tier, but its answer is what lets the text it read out.
func TierBeforeWork(v *Values, set Set) BeforeWork {
	none := BeforeWork{From: FromNone}
	if v == nil {
		return none
	}
	name, from := v.Owner, FromOwner
	if name == "" {
		name, from = v.Predicted, FromPredicted
	}
	t, ok := set.Find(name)
	if name == "" || !ok {
		return none
	}
	return BeforeWork{Name: name, From: from, NoArchitect: t.NoArchitect && (from == FromOwner || !v.PredictedByReader)}
}

// NeededReview are the tiers of the diff that ask for the review of the text, for a
// task that went out without it: the guess that let it pass was wrong. Nothing for a
// diff that is not read. A tier that left the set says nothing.
func NeededReview(actual *Actual, set Set) []string {
	if actual.StateOrPending() != StateComplete {
		return nil
	}
	var out []string
	for _, n := range actual.Names {
		if t, ok := set.Find(n); ok && !t.NoArchitect {
			out = append(out, n)
		}
	}
	return out
}

// Passed is the line for a task that skips the review, "" for one that needs it.
func (b BeforeWork) Passed() string {
	if !b.NoArchitect {
		return ""
	}
	who := "predicted"
	if b.From == FromOwner {
		who = "set by the owner"
	}
	return "passed by tier " + b.Name + " (" + who + ")"
}
