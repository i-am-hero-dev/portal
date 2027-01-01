package reaction_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/reaction/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// A verdict that is saved and has no comment yet is an earlier review all the same.
func TestRoundOf_ASavedVerdictWithoutItsComment(t *testing.T) {
	run := bson.NewObjectID()
	saved := func(v *taskmodel.Review, release bool) reaction.Record {
		return reaction.Record{Verdict: v, ForRelease: release, Attempts: []reaction.Attempt{{RunID: run}}}
	}
	ok := &taskmodel.Review{Verdict: taskmodel.ReviewOK, DecidedAt: decided}
	for name, c := range map[string]struct {
		record reaction.Record
		own    string
		want   int
	}{
		"an ok of another run":     {saved(ok, false), "", 2},
		"its own":                  {saved(ok, false), run.Hex(), 1},
		"no verdict yet":           {saved(nil, false), "", 1},
		"for the release":          {saved(ok, true), "", 1},
		"about the work of others": {saved(&taskmodel.Review{Verdict: taskmodel.ReviewBack, Foreign: true, DecidedAt: decided}, false), "", 1},
	} {
		records := mocks.NewByTask(t)
		records.EXPECT().ByTask(mock.Anything, mock.Anything).Return([]reaction.Record{c.record}, nil).Once()
		got, err := reaction.RoundOf(t.Context(), records, bson.NewObjectID(), nil, c.own)
		require.NoError(t, err)
		assert.Equal(t, c.want, got, name)
	}
	down := mocks.NewByTask(t)
	down.EXPECT().ByTask(mock.Anything, mock.Anything).Return(nil, errors.New("mongo is down")).Once()
	_, err := reaction.RoundOf(t.Context(), down, bson.NewObjectID(), nil)
	require.ErrorContains(t, err, "mongo is down")
}
