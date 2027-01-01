package storage

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// withRefusal is the list of refusals with the assigned session's one last, one entry per
// session. Never cut: readers count from their own point, and a dropped one may still count.
func withRefusal(fields ...bson.E) bson.D {
	others := bson.D{{Key: "$filter", Value: bson.D{
		{Key: "input", Value: emptyIfMissing("$refusals")},
		{Key: "cond", Value: bson.D{{Key: "$ne", Value: bson.A{"$$this.sessionID", "$assignment.sessionID"}}}},
	}}}
	own := append(bson.D{{Key: "sessionID", Value: "$assignment.sessionID"}, {Key: "assignedAt", Value: "$assignment.assignedAt"}}, fields...)
	return bson.D{{Key: "$concatArrays", Value: bson.A{others, bson.A{own}}}}
}

// refusing sets what the end of a refused assignment writes. fields are those of the
// refusal beside its session and time.
func refusing(at time.Time, fields ...bson.E) bson.D {
	all := append([]bson.E{{Key: "at", Value: at}}, fields...)
	given := bson.D{{Key: "sessionID", Value: "$assignment.sessionID"}, {Key: "at", Value: at}}
	work := bson.D{{Key: "$cond", Value: bson.A{ofHandOut, bson.A{given}, bson.A{}}}}
	return bson.D{
		{Key: "refusals", Value: withRefusal(all...)},
		{Key: "workRefusals", Value: bson.D{{Key: "$concatArrays", Value: bson.A{emptyIfMissing("$workRefusals"), work}}}},
	}
}

// ofHandOut is true while the assignment is one of the hand-out of work.
var ofHandOut = bson.D{{Key: "$and", Value: bson.A{
	bson.D{{Key: "$eq", Value: bson.A{"$assignment.byID", model.HandOutActor}}},
	bson.D{{Key: "$eq", Value: bson.A{"$assignment.note", model.WorkNote}}},
}}}
