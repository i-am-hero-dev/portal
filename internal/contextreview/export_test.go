package contextreview

// SetBeforeRecheck lets the external tests redescribe a context between
// filing the inbox item and re-checking the description.
func (r *Reviewer) SetBeforeRecheck(f func()) { r.beforeRecheck = f }
