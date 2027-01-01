package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// TaskHour is what one task cost in one hour (UTC).
type TaskHour struct {
	TaskID bson.ObjectID
	Hour   time.Time
	// USD is the price of the answers whose model has one.
	USD float64
	// UnpricedTokens counts the tokens of the answers whose model has none.
	UnpricedTokens int64
	// Models is the same work per model.
	Models []ModelTokens
}

// ChangedSession names a session whose usage was written at At.
type ChangedSession struct {
	TenantID  string    `bson:"tenantID"`
	SessionID string    `bson:"sessionID"`
	At        time.Time `bson:"updatedAt"`
}

// UsageByHour splits the usage of one session by task and hour, by the same
// rule as SumTaskUsage: an answer counts for every task whose interval covers
// it. So the hours of a task add up to its session spend.
func UsageByHour(usage []UsageEntry, ivs []Interval) []TaskHour {
	type key struct {
		task bson.ObjectID
		hour time.Time
	}
	byTask := map[bson.ObjectID][]Interval{}
	var order []bson.ObjectID
	for i := range ivs {
		id := ivs[i].TaskID
		if _, seen := byTask[id]; !seen {
			order = append(order, id)
		}
		byTask[id] = append(byTask[id], ivs[i])
	}
	at := map[key]int{}
	var out []TaskHour
	var models []modelSums // of out, by index
	for i := range usage {
		u := &usage[i]
		answer := answerTokens(u)
		for _, id := range order {
			if !coveredBy(u.At, byTask[id]) {
				continue
			}
			k := key{id, u.At.UTC().Truncate(time.Hour)}
			n, seen := at[k]
			if !seen {
				n = len(out)
				at[k] = n
				out = append(out, TaskHour{TaskID: id, Hour: k.hour})
				models = append(models, modelSums{})
			}
			models[n].add(&answer)
			if answer.Priced {
				out[n].USD += answer.USD
			} else {
				out[n].UnpricedTokens += u.In + u.Out + u.CacheRead + u.Cache5m + u.Cache1h
			}
		}
	}
	for n := range out {
		out[n].Models = models[n].list()
	}
	return out
}
