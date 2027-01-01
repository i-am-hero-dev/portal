package model

import "go.mongodb.org/mongo-driver/v2/bson"

// Turn is what is known of a tick beside its log.
type Turn struct {
	// Session is the run that hosts the tick, zero for the first tick of a session
	// and for every other run.
	Session bson.ObjectID `bson:"session,omitempty"`
	// Rules names the rules the session was started with. Only on its first tick.
	Rules string `bson:"rules,omitempty"`
	// From and To are its place in the events of the session, FromUSD is what the
	// session had cost before it.
	From    int64   `bson:"from,omitempty"`
	To      int64   `bson:"to,omitempty"`
	FromUSD float64 `bson:"fromUSD,omitempty"`
	// Done: its turn ended well and the session went on. USD is what it cost, State
	// what it left for the next one.
	Done  bool    `bson:"done,omitempty"`
	USD   float64 `bson:"usd,omitempty"`
	State string  `bson:"state,omitempty"`
}

// Host is the run of the runner domain in which it took place.
func (r *Run) Host() bson.ObjectID {
	if r.Session.IsZero() {
		return r.RunID
	}
	return r.Session
}

// Hosts are the runs of the runner domain behind these, each once.
func Hosts(runs []Run) []bson.ObjectID {
	out, seen := make([]bson.ObjectID, 0, len(runs)), make(map[bson.ObjectID]bool, len(runs))
	for i := range runs {
		if id := runs[i].Host(); !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
