//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/questiontriage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/utc"
)

func TestBudget_CallsAtOnceStayUnderTheLimit(t *testing.T) {
	ses := dockermongo.OwnDatabase(t)
	b, day := questiontriage.NewMongoBudget(ses, 1000), utc.Now()
	got := make(chan bool, 30)
	for range 30 {
		go func() {
			ok, err := b.Reserve(context.Background(), day, 100)
			got <- ok && err == nil
		}()
	}
	n := 0
	for range 30 {
		if <-got {
			n++
		}
	}
	assert.LessOrEqual(t, n, 10)
	var row struct {
		Micros int64 `bson:"micros"`
	}
	require.NoError(t, ses.Collection("question_triage_spend").FindOne(context.Background(), bson.D{}).Decode(&row))
	assert.EqualValues(t, n*100, row.Micros)
	require.NoError(t, b.Return(context.Background(), day, 500))
	ok, err := b.Reserve(context.Background(), day, 500)
	require.NoError(t, err)
	assert.True(t, ok, "returned money can be used again")
	ok, err = b.Reserve(context.Background(), day.Add(24*time.Hour), 1000)
	require.NoError(t, err)
	assert.True(t, ok, "a new day starts empty")
	ok, err = b.Reserve(context.Background(), day.Add(24*time.Hour), 100)
	require.NoError(t, err)
	assert.False(t, ok, "a full day has no room")
}
