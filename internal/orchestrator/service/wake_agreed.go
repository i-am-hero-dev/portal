package service

import "iamhero.dev/internal/orchestrator/model"

// agreedAsked says what to do about a question that the older agreement cannot answer.
func agreedAsked(e *model.Event) string {
	s := e.TaskKey + " is held by question " + e.Detail + ", asked after two models had agreed on a decision. "
	if u := e.Undecided; u != nil {
		return s + "Comment " + u.CommentID + " waits for an answer of " + u.Waits + ": ask for it in this run, and write no other one"
	}
	return s +
		"The older \"Agree\" is refused as an answer: write a new decision comment that names " + e.Detail + " and the answer you recommend, and start_review with kind decision. " +
		"They agree: ask_owner with its id, the answer and both comments in positions. Else it stays open for the owner"
}
