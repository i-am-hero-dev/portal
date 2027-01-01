package orchestrator

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
)

// BudgetNotice is what the owner is told of a budget, with the numbers of the
// moment it was noticed. One that cannot be written travels as it is, in the
// workflow of the project, until it is.
type BudgetNotice struct {
	Budget
	Kind model.Notice
	// At is the moment of the numbers, Day its UTC day, and Since when the limit
	// was set: a limit that is set again is told of again.
	At    time.Time
	Day   string
	Since time.Time
	// WorkUSD is what the orchestrator and its runs spent that day, ReviewsUSD
	// what the reviews did, whichever budget it is about.
	WorkUSD, ReviewsUSD float64
	// PerHour is the rate of the last hours. RunsOut is when the budget is used
	// up at that rate; zero when it lasts for the day.
	PerHour float64
	RunsOut time.Time
	// OtherUsed: the other budget is used up too.
	OtherUsed bool
	// Late says what happened between At and the moment it is written.
	Late Late `json:",omitempty"`
}

// Late is why a notice does not describe the present any more, "" when it does.
type Late string

// The reasons.
const (
	LateHours   Late = "hours"   // a warning whose forecast is not the one of now
	LateStopped Late = "stopped" // a warning, and the budget reached its limit since
	LateDay     Late = "day"     // its day is over
)

// NoteID is the id of the note in the inbox. The same notice always has the same
// one, so whoever writes it, and however often, the owner gets one note.
func (n *BudgetNotice) NoteID(projectID bson.ObjectID) bson.ObjectID {
	sum := sha256.Sum256(fmt.Appendf(nil, "budget %s %s %s %d %g", projectID.Hex(), n.Kind, n.Day, n.Since.UnixMilli(), n.LimitUSD))
	id := bson.ObjectID(sum[:12])
	if day, err := time.Parse(time.DateOnly, n.Day); err == nil { // the first bytes of an id are a time
		binary.BigEndian.PutUint32(id[:4], uint32(day.Unix())) //nolint:gosec // a day of this century
	}
	return id
}

// Same reports whether both are the same notice, noticed twice.
func (n *BudgetNotice) Same(o *BudgetNotice) bool {
	return n.Kind == o.Kind && n.Day == o.Day && n.Since.Equal(o.Since) && n.LimitUSD == o.LimitUSD
}
