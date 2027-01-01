package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// A kind of reader that was not there at the last look is stored with the time, which
// is what wakes the orchestrator. One that stays or leaves does not.
func TestReadingService_SawReaders_OnlyANewKindHasATime(t *testing.T) {
	now := utc.Now()
	for name, c := range map[string]struct {
		before, now []string
		write, at   bool
	}{
		"nobody, still":     {nil, []string{}, false, false},
		"one came":          {nil, []string{"hosted"}, true, true},
		"it stays":          {[]string{"hosted"}, []string{"hosted"}, false, false},
		"it left":           {[]string{"hosted"}, []string{}, true, false},
		"it came back":      {[]string{}, []string{"hosted"}, true, true},
		"another kind came": {[]string{"hosted"}, []string{"hosted", "open"}, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			k := &model.Task{ID: bson.NewObjectID(), Reading: &model.Reading{ID: bson.NewObjectID(), Readers: c.before}}
			storage := mocks.NewReadingStorage(t)
			if c.write {
				storage.EXPECT().SetReaders(mock.Anything, k.ID, k.Reading.ID, c.now, mock.Anything).
					Run(func(_ context.Context, _, _ bson.ObjectID, _ []string, at *time.Time) {
						require.Equal(t, c.at, at != nil)
					}).Return(true, nil).Once()
			}
			require.NoError(t, NewReadingService(storage, nil, zap.NewNop()).SawReaders(testCtx(), k, c.now, now))
		})
	}
}
