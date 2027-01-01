// Package tiercalib measures how good the tier prediction is, per project, from
// what the tasks themselves recorded: the predicted tier against the actual
// tier read from the diff, the owner's own changes, and the split proposals.
//
// The actual tier is the truth, so a disagreement is not a fault to fix on the
// task; it is a measure of the tier descriptions the predictor reads. The owner
// reads these numbers in a retrospective and rewrites descriptions. Nothing
// here asks anybody anything or blocks anything.
//
// Only paths can decide the actual tier. With the built-in set most tiers have
// no paths, so for them agreement with the diff says little; that is why
// coverage is shown first, and why the owner's labels (Labels) are a separate
// number.
//
// The numbers are computed by streaming the project's tasks once (see
// Accumulator), so a project of any size is never held in memory. A count
// keeps the keys of its tasks only when it is the group that was asked for
// (Group): every number on the page links to a page that lists that group.
package tiercalib

// Tasks is a count and, for the one group asked for, the keys behind it.
type Tasks struct {
	N    int
	Keys []string
}

// RefKind says what an end of an owner change is.
type RefKind string

// The three things an end of an owner change can be. A separate kind, not a
// reserved name, because "none" and "cleared" are valid tier names.
const (
	RefTier    RefKind = "tier"
	RefNone    RefKind = "none"
	RefCleared RefKind = "cleared"
)

// Ref is one end of an owner change: a tier, nothing (there was no value
// before), or cleared (the owner removed the value).
type Ref struct {
	Kind RefKind
	Name string // the tier name, for RefTier only
}

// Coverage says how much of the done work the diff could judge.
type Coverage struct {
	// Decided: the actual set is complete and not empty: paths decided it.
	Decided Tasks
	// Neutral: complete and empty: no path of any tier was touched. The
	// effective tier fell back to the prediction, which proves nothing.
	Neutral Tasks
	// Unknown: the diff was unavailable, not applicable, never read, or the
	// task has no tier values at all.
	Unknown Tasks
}

// Agreement is how the prediction compared with the diff, for tasks that the
// diff decided and that had a prediction.
type Agreement struct {
	// Exact: the actual set is exactly {predicted}.
	Exact Tasks
	// Contains: predicted is in the actual set, which has other tiers too.
	Contains Tasks
	// Miss: predicted is not in the actual set.
	Miss Tasks
}

// N is the number of tasks compared.
func (a *Agreement) N() int { return a.Exact.N + a.Contains.N + a.Miss.N }

// TierRow is the agreement of the tasks predicted as one tier.
type TierRow struct {
	Predicted string
	Agreement
}

// OwnerChange is "the owner set To where there was From": how often.
type OwnerChange struct {
	From, To Ref
	Tasks
}

// Splits counts the split proposals by how they ended.
type Splits struct {
	Accepted, Refused, Waiting, Replaced Tasks
}

// Label is the owner's own judgement of a task's tier, from the labelled
// sample (the seam where it plugs in).
type Label struct {
	TaskKey string
	Tier    string
}

// LabelRow is agreement with the owner's labels for one labelled tier.
type LabelRow struct {
	Label        string
	Agree, Other Tasks
}

// LabelReport is the prediction against the owner's labels: a number apart
// from the diff-based ones, because labels judge what paths cannot.
type LabelReport struct {
	// Sample is how many labels the project has; Labelled is how many of those
	// tasks have a prediction to compare (the rest cannot be judged yet).
	Sample   int
	Labelled int
	Agree    int
	ByTier   []LabelRow
}

// Report is everything the calibration page shows for one project.
type Report struct {
	// Done is every done task; the three coverage groups add up to it.
	Done     Tasks
	Coverage Coverage
	// ByTier has a row per predicted tier; Total adds them up.
	ByTier []TierRow
	Total  Agreement
	// Unpredicted: decided tasks that had no prediction. They are neither a
	// hit nor a miss, so they are in no column of the agreement table.
	Unpredicted  Tasks
	OwnerChanges []OwnerChange
	Splits       Splits
	// Labels is nil while the project has no labelled sample.
	Labels *LabelReport
	// Wanted is the group asked for (Accumulator's want), with all its keys.
	Wanted Tasks
}
