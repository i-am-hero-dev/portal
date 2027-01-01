package views

// onPage: the open page has this line as it is now.
func (d *SessionData) onPage(e *sessionLine) bool {
	return d.After > 0 && max(e.Seq, e.openedAt) <= d.After && e.Seq >= d.From
}

// oldest is the position of the oldest line.
func (d *SessionData) oldest() int64 {
	if len(d.Events) == 0 {
		return 0
	}
	return d.Events[len(d.Events)-1].Seq
}
