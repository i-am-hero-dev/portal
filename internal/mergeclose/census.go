package mergeclose

import (
	"context"
	"errors"
	"reflect"
	"time"
)

// Census is what one read found of the open tasks whose merges are on production.
type Census struct {
	Open     int        `json:"open"`     // not done or cancelled, where deliveries are
	Eligible int        `json:"eligible"` // of Merged, those with an ok on every head
	Merged   []Evidence `json:"merged"`
	// Read is a digest of what was read: it tells two reads apart also where the fields
	// above do not.
	Read string `json:"read"`
}

// Evidence is one open task whose pull requests are all merged and live.
type Evidence struct {
	Key    string       `json:"key"`
	Status string       `json:"status"`
	Pulls  []HeadReview `json:"pulls"`
}

// HeadReview is a merged pull request and why its head has no ok that stands, "" when it has.
type HeadReview struct {
	Pull string `json:"pull"`
	Head string `json:"head"`
	Why  string `json:"why,omitempty"`
}

// Counted is a census and an instant at which all of it held.
type Counted struct {
	At time.Time `json:"at"`
	Census
}

// Count reads until two reads in a row found the same. The database has no snapshots (it is
// no replica set), but what was the same before and after an instant held at that instant.
func Count(ctx context.Context, read func(context.Context) (Census, error), now func() time.Time, tries int) (Counted, error) {
	last, err := read(ctx)
	if err != nil {
		return Counted{}, err
	}
	for range tries {
		at := now()
		next, err := read(ctx)
		if err != nil {
			return Counted{}, err
		}
		if reflect.DeepEqual(last, next) {
			return Counted{At: at, Census: next}, nil
		}
		last = next
	}
	return Counted{}, errors.New("no two reads in a row found the same: run it again")
}
