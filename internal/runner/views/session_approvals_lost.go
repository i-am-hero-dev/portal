package views

// lostWord stands in the header in place of the count.
func (d *ApprovalsData) lostWord() string {
	switch {
	case d.OutOfReach:
		return "· connection lost"
	case d.Stopped:
		return "· agent stopped"
	}
	return "· session cannot go on"
}

// retryNote says what Retry does to the requests below it.
func (d *ApprovalsData) retryNote() string {
	if d.OutOfReach {
		return "Retry connects to the agent again. If the agent has stopped, it starts again and asks anew. Retry approves nothing by itself."
	}
	return "Retry starts the agent again. It does not run the request below: the agent asks again if it still needs it."
}

// unconfirmed is said of an answer that was on its way when the agent was lost.
func (d *ApprovalsData) unconfirmed() string {
	if d.OutOfReach {
		return "The connection to the agent is lost, and nobody confirmed that this answer reached it. If the agent still waits for it, it is passed on after a Retry."
	}
	return "The agent is gone, and nobody confirmed that this answer reached it."
}
