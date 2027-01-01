package service_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/mocks"
)

// Who is at work is what the facts read, tested in storage: it is asked as of now.
func TestAtWork(t *testing.T) {
	w := newWorld(t)
	w.skip = time.Hour
	handed := []bson.ObjectID{bson.NewObjectID()}
	want := map[string]bool{"one": true}
	w.cfg.Facts.(*mocks.RunFacts).EXPECT().AtWork(mock.Anything, []string{"one", "unknown"}, handed, mock.MatchedBy(func(at time.Time) bool {
		return at.Sub(w.now()).Abs() < time.Minute
	})).Return(want, nil).Once()
	got, err := w.svc.AtWork(w.ctx, []string{"one", "unknown"}, handed)
	require.NoError(t, err)
	assert.Equal(t, want, got)
}
