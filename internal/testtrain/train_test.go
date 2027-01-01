package testtrain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// Two tasks share a job: each has its comment and its message.
func TestOnceID(t *testing.T) {
	one, other, job := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	assert.Equal(t, onceID(one, job), onceID(one, job))
	assert.NotEqual(t, onceID(one, job), onceID(other, job))
	assert.NotEqual(t, onceID(one, job), onceID(one, bson.NewObjectID()))
}

func TestRecent(t *testing.T) {
	all := append(make([]Train, 0, maxStale+6), Train{SHA: "current"})
	for range maxStale + 5 {
		all = append(all, Train{ID: bson.NewObjectID(), Stale: true})
	}
	last := all[len(all)-1].ID
	got := recent(all)
	require.Len(t, got, maxStale+1)
	assert.Equal(t, "current", got[0].SHA)
	assert.Equal(t, last, got[maxStale].ID)
}
