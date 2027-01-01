package model

// Delivery is what happened to the full text of an owner line: how many
// member sessions have it and how many could not be reached. The panel shows
// it under the field, so a stored line is never taken for a delivered one.
type Delivery struct {
	// LineID is the owner line; a retry names it.
	LineID string
	// Members is how many member sessions the line was meant for.
	Members int
	// Sent counts the members that have the text, now or from an earlier try.
	Sent int
	// Failed counts the members whose message could not be queued; a retry
	// sends to them only.
	Failed int
	// MembersUnknown is set when the member list could not be read, so
	// nothing was sent. It is not the same as a room nobody listens to.
	MembersUnknown bool
}

// Complete says nobody is left to send to.
func (d *Delivery) Complete() bool { return !d.MembersUnknown && d.Failed == 0 }
