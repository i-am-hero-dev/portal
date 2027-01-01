package reaction

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tasktier"
)

// Whose verdict is a record alone, whatever it says.
func TestRequest_RecordOnly(t *testing.T) {
	id, next := bson.NewObjectID(), bson.NewObjectID()
	mine, other := []Attempt{{RunID: id, Session: "codex-a"}}, []Attempt{{RunID: next, Session: "codex-a"}}
	for name, tc := range map[string]struct {
		r     Record
		alone bool // is its verdict a record alone
	}{
		"it waits":                             {Record{State: StateRequested, Attempts: mine}, false},
		"replaced":                             {Record{State: StateRequested, Stale: true, Attempts: mine}, true},
		"it gave its ok, then replaced":        {Record{State: StateOK, Stale: true, Attempts: mine}, true},
		"it sent it back, then replaced":       {Record{State: StateBack, Stale: true, Attempts: mine}, true},
		"another one gave the ok":              {Record{State: StateOK, Stale: true, Attempts: append(mine[:1:1], other...)}, true},
		"the ok of another review was taken":   {Record{State: StateOK, Taken: true, Stale: true, Attempts: mine}, true},
		"the commit came back":                 {Record{State: StateRequested, Earlier: mine, Attempts: other}, true},
		"the commit came back and has its ok":  {Record{State: StateOK, Earlier: mine, Attempts: other}, true},
		"its time was over, nothing newer yet": {Record{State: StateRequested, Attempts: []Attempt{{RunID: id, Session: "codex-a", Problem: "no verdict"}}}, false},
	} {
		tc.r.Review = tasktier.ReviewCodex
		q := RequestOf([]Record{tc.r}, id.Hex())
		require.NotNil(t, q, name)
		assert.Equal(t, tc.alone, q.RecordOnly() != "", name)
	}
}
