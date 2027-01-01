package views

import "iamhero.dev/internal/tasktier"

// UnknownText is the chip for a tier that is not trusted for gating (the
// wording is shared with the subtask rows, see tasktier.UnknownLabel).
func (v *TaskBlockView) UnknownText() string {
	t, _ := tasktier.UnknownLabel(&v.View)
	return t
}

// UnknownTitle explains the chip on hover (and to a screen reader).
func (v *TaskBlockView) UnknownTitle() string {
	_, t := tasktier.UnknownLabel(&v.View)
	return t
}

// RowShown: the header row is drawn when the panel would be (see Shown).
func (v *TaskBlockView) RowShown() bool { return v.Shown() }
