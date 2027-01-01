package views

// evTitle is the hover text of a one-line activity row: who did it and the
// full text. The actor goes first because a long agent name
// ("token · key 3f9a1c @ machine") is what the row clips.
func evTitle(e ActivityEvent) string {
	if e.Tip == "" {
		return ""
	}
	return e.Source + " " + e.Tip
}
