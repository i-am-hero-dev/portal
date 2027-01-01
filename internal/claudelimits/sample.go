package claudelimits

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Retention is how long samples are kept: the forecast needs a week of
// history and the owner may look back over a month.
const Retention = 35 * 24 * time.Hour

// BucketSize is the spacing of stored samples: a profile has at most one per
// bucket, the newest. The runner says hello every few seconds; the history
// only needs a reading every ten minutes.
const BucketSize = 10 * time.Minute

// Sample is one stored reading of a profile, or the reason there was none.
type Sample struct {
	ID         bson.ObjectID `bson:"_id,omitempty"`
	TenantID   string        `bson:"tenantID"`
	RunnerID   bson.ObjectID `bson:"runnerID"`
	Profile    string        `bson:"profile"`
	Bucket     int64         `bson:"bucket"`     // MeasuredAt / BucketSize
	MeasuredAt time.Time     `bson:"measuredAt"` // the TTL clock; the time of arrival for a failed read
	ReceivedAt time.Time     `bson:"receivedAt"`
	Weekly     Window        `bson:"weekly"`
	FiveHour   Window        `bson:"fiveHour"`
	Source     string        `bson:"source,omitempty"`
	Reason     string        `bson:"reason,omitempty"`
}

// BucketOf is the bucket a time falls in.
func BucketOf(t time.Time) int64 { return t.Unix() / int64(BucketSize/time.Second) }

// Reading pairs a reported limit sample with its runner profile.
type Reading struct {
	Profile string
	Limits  *Limits
}

// Storage keeps the samples. Every call names the tenant: a runner's hello
// carries no session, so the tenant is the runner's own, not read from the
// context, and every filter holds it.
type Storage interface {
	// Record stores the limits of one profile of one runner: one sample per
	// bucket, a later one in the same bucket replaces the earlier. A value
	// with nothing to store (no numbers and no reason) stores nothing.
	Record(ctx context.Context, tenantID string, runnerID bson.ObjectID, profile string, l *Limits, now time.Time) error
	// RecordChanged batches readings and writes only missing or changed samples.
	RecordChanged(ctx context.Context, tenantID string, runnerID bson.ObjectID, readings []Reading, now time.Time) error
	// History lists the profile's samples measured at or after since, oldest first.
	History(ctx context.Context, tenantID string, runnerID bson.ObjectID, profile string, since time.Time) ([]Sample, error)
	// EnsureIndexes creates the unique key and the retention index.
	EnsureIndexes(ctx context.Context) error
}
