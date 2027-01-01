//go:build integration

package storage

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/pkg/utc"
)

func finding(project bson.ObjectID, line int, at time.Time) model.Finding {
	return model.Finding{ProjectID: project, Repo: repo, SHA: "a1b2c3d4", Rule: "secret", Path: "app/config.go", PathID: "p1", Line: line, FoundAt: at}
}

// A new finding waits for its task from its insert on; a line read again keeps its record
// and its mark; one from before tasks were made waits for nothing.
func TestMongo_FindingsWaitForTheirTask(t *testing.T) {
	ctx, s, project := open(t)
	at := utc.Now().Truncate(time.Millisecond)
	require.NoError(t, s.AddFindings(ctx, []model.Finding{finding(project, 1, at), finding(project, 2, at.Add(time.Second))}))
	_, err := s.findings.InsertOne(ctx, bson.D{{Key: "_id", Value: bson.NewObjectID()}, {Key: fieldTenant, Value: "alice"}, {Key: fieldProject, Value: project},
		{Key: fieldRepo, Value: repo}, {Key: fieldRule, Value: "secret"}, {Key: fieldPathID, Value: "p1"}, {Key: fieldSHA, Value: "a1b2c3d4"}, {Key: "line", Value: 9}, {Key: fieldFound, Value: at.Add(-time.Hour)}})
	require.NoError(t, err) // stored before this change: no mark

	got, err := s.Waiting(ctx, 10)
	require.NoError(t, err)
	require.Len(t, got, 2, "the old finding is not taken")
	assert.Equal(t, []int{1, 2}, []int{got[0].Line, got[1].Line}, "oldest first")

	require.NoError(t, s.AddFindings(ctx, []model.Finding{finding(project, 1, at.Add(time.Hour))}), "read again")
	again, err := s.Waiting(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, got[0].ID, again[0].ID, "the stored record stays")

	// A failure goes after the untried; a link ends the wait, and a repeat changes nothing.
	require.NoError(t, s.Tried(ctx, got[0].ID, at))
	tried, err := s.Waiting(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, []int{2, 1}, []int{tried[0].Line, tried[1].Line})
	require.NoError(t, s.Linked(ctx, got[0].ID, "DEMO-7"))
	require.NoError(t, s.Linked(ctx, got[0].ID, "DEMO-8"))
	left, err := s.Waiting(ctx, 10)
	require.NoError(t, err)
	require.Len(t, left, 1)
	all, _, err := s.Findings(ctx, project, 10)
	require.NoError(t, err)
	for _, f := range all {
		if f.ID == got[0].ID {
			assert.Equal(t, "DEMO-7", f.TaskKey, "the first link stands")
			assert.False(t, f.Waits)
		}
	}
}
