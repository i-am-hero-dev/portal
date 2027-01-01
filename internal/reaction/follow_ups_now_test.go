package reaction

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// What the sweep does with the follow-ups that the answer of an asked run left unfiled.
func TestRecord_FollowUpsNow(t *testing.T) {
	id, next := bson.NewObjectID(), bson.NewObjectID()
	mine := []Attempt{{RunID: id, Session: "codex-a"}}
	over := []Attempt{{RunID: id, Session: "codex-a", Problem: "no verdict"}}
	after := append(over[:1:1], Attempt{RunID: next, Session: "codex-b"})
	for name, tc := range map[string]struct {
		r          Record
		file, drop bool
	}{
		"not settled yet":                    {Record{State: StateRequested, Attempts: mine}, false, false},
		"its ok was taken":                   {Record{State: StateOK, Attempts: mine}, true, false},
		"its back was taken, then replaced":  {Record{State: StateBack, Stale: true, Attempts: mine}, true, false},
		"replaced before it was settled":     {Record{State: StateRequested, Stale: true, Attempts: mine}, false, true},
		"ended by somebody":                  {Record{State: StateRequested, Attempts: []Attempt{{RunID: id, Cancelled: true}}}, false, true},
		"the commit came back":               {Record{State: StateRequested, Earlier: mine}, false, true},
		"its time was over":                  {Record{State: StateRequested, Attempts: over}, true, false},
		"another reviewer has it":            {Record{State: StateRequested, Attempts: after}, true, false},
		"another one gave the ok":            {Record{State: StateOK, Attempts: after}, true, false},
		"the ok of another review was taken": {Record{State: StateOK, Taken: true, Attempts: mine}, true, false},
	} {
		file, drop := tc.r.FollowUpsNow(id)
		assert.Equal(t, [2]bool{tc.file, tc.drop}, [2]bool{file, drop}, name)
	}
}
