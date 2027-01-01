package model

import "time"

// Hold is who holds a task and who is waiting on the owner for it, as stored
// on the task: the claim says which session holds it, the open questions say
// which sessions asked the owner something and have no answer yet.
type Hold struct {
	// ClaimActor is the actor id of the active claim, "" if none. Whether it is
	// a given session's, only the session can tell (Session.Holds).
	ClaimActor string
	// QuestionSessions has one entry per question waiting for the owner: the session that
	// asked, or "" when the asker did not name its session.
	QuestionSessions []string
}

// NewHold reads the hold off a task at now. Nobody holds a deleted task and
// its questions wait for no answer, although both are still stored on it.
func NewHold(t *Task, now time.Time) Hold {
	var h Hold
	if t.DeletedAt != nil {
		return h
	}
	if t.Claim.ActiveAt(now) {
		h.ClaimActor = t.Claim.ActorID
	}
	for i := range t.Questions {
		if q := &t.Questions[i]; q.WaitsForOwner() && !t.SetAside(q) {
			h.QuestionSessions = append(h.QuestionSessions, t.Questions[i].SessionID)
		}
	}
	return h
}

// Asks reports whether the session has an open question to the owner: one it
// named itself, or an unnamed one while it holds the claim (holder).
func (h Hold) Asks(sessionID string, holder bool) bool {
	for _, q := range h.QuestionSessions {
		if q == sessionID || (q == "" && holder) {
			return true
		}
	}
	return false
}
