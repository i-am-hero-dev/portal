package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
)

// HourSpend is what one source (a session or a run) cost one task in one
// hour (UTC). The chart of the project page sums these rows.
type HourSpend struct {
	ProjectID bson.ObjectID `bson:"projectID"`
	TaskID    bson.ObjectID `bson:"taskID"`
	Hour      time.Time     `bson:"hour"`
	USD       float64       `bson:"usd"`
	// UnpricedTokens is work whose model has no price: tokens, not dollars.
	UnpricedTokens int64 `bson:"unpricedTokens"`
	// Models is the work of a session per model. A row of a run has none (the
	// run keeps its own), nor has one stored before they were kept.
	Models []eventmodel.ModelTokens `bson:"models,omitempty"`
}

// SessionSpend is what one session did for one task, all hours together.
type SessionSpend struct {
	// Models may name a model once per hour.
	Models []eventmodel.ModelTokens
	// Incomplete: some row was stored before the models were kept, and the
	// waiter makes it again.
	Incomplete bool
}

// SessionSource starts the source name of the rows a session made.
const SessionSource = "session:"

// Mark says how far the roll-up has read one kind of source.
type Mark struct {
	At time.Time `bson:"at"`
	// Prices is the date of the price table and the version of the rows they
	// were made with. Another value means every row is made again.
	Prices string `bson:"prices"`
	// Failed are the sources that could not be summed; they are tried again.
	// No omitempty: an empty list must replace the stored one.
	Failed []FailedSource `bson:"failed"`
}

// FailedSource is one session or run that could not be summed.
type FailedSource struct {
	Tenant string    `bson:"tenant"`
	Name   string    `bson:"name"`
	At     time.Time `bson:"at"`
	Tries  int       `bson:"tries"`
	// Next is when it is tried again.
	Next time.Time `bson:"next"`
}

// TaskBar is what one task cost in one bar of the chart, a day or an hour.
type TaskBar struct {
	At             time.Time     `bson:"at"`
	TaskID         bson.ObjectID `bson:"taskID"`
	USD            float64       `bson:"usd"`
	UnpricedTokens int64         `bson:"unpricedTokens"`
}
