package tasktier

// HasTier says whether a task has anything to show about its tier: its project
// has a confirmed repo, or values were stored before the repo went away. A
// task with none gets no tier row and no tier chip anywhere.
func (v *TaskView) HasTier() bool {
	vals := v.Values
	return v.Effective.Applies || vals.Owner != "" || vals.Predicted != "" ||
		vals.Actual.StateOrPending() != StatePending || len(vals.History) > 0
}

// UnknownLabel is the chip text for a tier that is not trusted for gating, with
// a longer explanation for the hover title. A bare "UNKNOWN" told the owner
// nothing: the reason is almost always that the diff has not been read yet. The
// gating rule itself is unchanged (see Resolve); only the wording is here, so
// the task header, the panel and the subtask rows all say the same thing.
func UnknownLabel(v *TaskView) (text, title string) {
	if v.Reading {
		return "READING…", "The repo's tier file is being read for the first time. Until then no tier can be trusted."
	}
	if len(v.Effective.Names) == 0 {
		return "NO TIER YET", "No tier applies yet: nothing was predicted and the diff was not read."
	}
	title = "Not trusted for gating: the tier shown is the prediction, and the actual tier from the diff is not known yet."
	switch v.Values.Actual.StateOrPending() {
	case StatePending:
		return "DIFF NOT READ YET", title
	case StateUnavailable:
		return "DIFF NOT READABLE", title
	}
	return "UNKNOWN", title
}
