package model

// ListNeeds is what a list of tasks needs beyond the fields every row shows.
type ListNeeds struct {
	// ClosedRows: closed tasks are shown too. Without it they carry only the
	// fields that count and name a parent.
	ClosedRows bool
	// Description: a search looks in it.
	Description bool
}
