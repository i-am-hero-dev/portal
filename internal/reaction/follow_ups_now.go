package reaction

import (
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// FollowUpsNow says what to do with the follow-ups that the answer of the asked run left
// unfiled: file them, drop them, or neither while the record still waits for that run. It is
// the rule of the answer itself: a review that was ended or replaced makes no work.
func (r *Record) FollowUpsNow(run bson.ObjectID) (file, drop bool) {
	i := slices.IndexFunc(r.Attempts, func(a Attempt) bool { return a.RunID == run })
	if i < 0 { // it is in Earlier: the record was replaced and came back
		return false, true
	}
	last := i == len(r.Attempts)-1
	if r.SettledBy(run) {
		return true, false // its verdict was taken, whatever came after
	}
	if r.Attempts[i].Cancelled || r.Stale {
		return false, true
	}
	return !last || !waits(r, &r.Attempts[i]), false
}

// SettledBy says whether the verdict of run is the one that settled the record.
func (r *Record) SettledBy(run bson.ObjectID) bool {
	a := r.Last()
	return a != nil && a.RunID == run && !r.Taken && (r.State == StateOK || r.State == StateBack)
}

// TookLate says whether the answer of run that comment holds was taken as a late one, also
// when the record was replaced afterwards.
func (r *Record) TookLate(run, comment bson.ObjectID) bool {
	taken := func(a Attempt) bool { return a.RunID == run && slices.Contains(a.AnsweredLate, comment) }
	return slices.ContainsFunc(r.Attempts, taken) || slices.ContainsFunc(r.Earlier, taken)
}
