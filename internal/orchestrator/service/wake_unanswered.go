package service

import "iamhero.dev/internal/orchestrator/model"

// unanswered says what to do when a hosted round left a decision comment without an answer.
func unanswered(e *model.Event) string {
	s := e.TaskKey + " got no answer to the decision in comment " + e.Detail + ": its hosted round ended without one"
	const named = " that names this comment id. A WAL line that gives a reason instead names it too"
	if e.OfClaude {
		return s + ". Claude has to answer it: send an open Claude Code session a send_session_message" + named
	}
	if e.Spent {
		return s + ". No other hosted round starts for this comment: send an open Codex session listed for reviews a send_session_message" + named
	}
	return s + ". Start it again: start_review with kind decision and this comment_id; when that is refused because no computer hosts it or the hosted sessions gave no answer, send an open Codex session listed for reviews a send_session_message" + named +
		". When it says another model has to answer, send it to an open Claude Code session. When it is refused because the comment is answered or a session is on it already, send nothing and write that WAL line with this comment id"
}
