package orchestrator

import (
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
)

// RunCursor is where a page of runs, the newest first, goes on: after the run
// that started At with this id. Two runs can start in the same millisecond, so
// the time alone would leave one of them out. Without an id it is a moment, and
// the page has the runs before it. Zero is the newest page.
type RunCursor struct {
	At    time.Time
	RunID bson.ObjectID
}

// AfterRun is the cursor of the page after one that ends with r.
func AfterRun(r *model.Run) RunCursor { return RunCursor{At: r.At, RunID: r.RunID} }

// IsZero reports the newest page.
func (c RunCursor) IsZero() bool { return c.At.IsZero() }

// String is what ParseRunCursor reads.
func (c RunCursor) String() string {
	ms := strconv.FormatInt(c.At.UnixMilli(), 10)
	if c.RunID.IsZero() {
		return ms
	}
	return ms + "_" + c.RunID.Hex()
}

// ParseRunCursor reads the text of a cursor, also of one without an id.
func ParseRunCursor(s string) (c RunCursor, ok bool) {
	at, id, both := strings.Cut(s, "_")
	ms, err := strconv.ParseInt(at, 10, 64)
	if err != nil || ms <= 0 {
		return RunCursor{}, false
	}
	c.At = time.UnixMilli(ms).UTC()
	if both {
		if c.RunID, err = bson.ObjectIDFromHex(id); err != nil {
			return RunCursor{}, false
		}
	}
	return c, true
}
