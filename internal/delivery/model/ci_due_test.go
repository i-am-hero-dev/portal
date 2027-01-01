package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// The mark is of a head: it goes with it, and stays after the merge as the result does.
func TestAskResult_TheHeadMoves(t *testing.T) {
	a, b := "aaaaaaaa", "bbbbbbbb"
	for name, tc := range map[string]struct {
		next PR
		due  bool
	}{
		"the merge":  {PR{State: PRMerged, HeadSHA: a}, true},
		"a new head": {PR{State: PROpen, HeadSHA: b}, false},
	} {
		was := Delivery{PRs: []PR{{Repo: "acme/app", Number: 7, State: PROpen, HeadSHA: a}}}
		require.False(t, was.AskResult("acme/app", b, CIDue{ID: bson.NewObjectID()}), name)
		require.True(t, was.AskResult("Acme/App", a, CIDue{ID: bson.NewObjectID()}), name)
		tc.next.follow(&was.PRs[0])
		assert.Equal(t, tc.due, tc.next.CIDue != nil, name)
	}
}
