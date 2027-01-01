package model

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func closedTasks(n int, tiers ...string) []ClosedTask {
	out := make([]ClosedTask, n)
	for i := range out {
		out[i] = ClosedTask{Tiers: tiers, Version: "v1", AgentWorked: true, DoneTask: DoneTask{
			ID: bson.NewObjectID(), Key: fmt.Sprintf("DEMO-%d", i+1), Title: "Task",
			DoneAt: time.Date(2026, 12, 1+i, 0, 0, 0, 0, time.UTC),
		}}
	}
	return out
}

// Six done tasks, two of them with unknown spend: four are not enough.
func TestNewEstimates_UnknownIsLeftOutBeforeTheThreshold(t *testing.T) {
	tasks := closedTasks(6, "2")
	totals := map[bson.ObjectID]Total{}
	for i := range tasks[:5] {
		totals[tasks[i].ID] = Total{USD: float64(i), Partial: i == 0} // the sixth has no record at all
	}
	got := NewEstimates(bson.NewObjectID(), tasks, totals)
	require.Len(t, got, 1)
	assert.Equal(t, 4, got[0].Known)
	assert.Equal(t, 2, got[0].LeftOut)
	assert.False(t, got[0].Enough())
}

func TestNewEstimates_MedianQuartilesAndTheirTasks(t *testing.T) {
	project, tasks := bson.NewObjectID(), closedTasks(7, "1")
	totals := map[bson.ObjectID]Total{}
	for i, usd := range []float64{9, 1, 4, 2, 16, 3, 5} {
		totals[tasks[i].ID] = Total{USD: usd}
	}
	got := NewEstimates(project, tasks, totals)
	require.Len(t, got, 1)
	e := got[0]
	assert.True(t, e.Enough())
	assert.Equal(t, project, e.ProjectID)
	assert.InDelta(t, 4, e.MedianUSD, 1e-9)
	assert.InDelta(t, 2.5, e.P25USD, 1e-9)
	assert.InDelta(t, 7, e.P75USD, 1e-9)
	require.Len(t, e.Tasks, 7)
	assert.Equal(t, "DEMO-7", e.Tasks[0].Key, "the last finished first")
	assert.InDelta(t, 5, e.Tasks[0].USD, 1e-9)
	assert.Equal(t, "v1", e.Tasks[0].Version)
}

func TestNewEstimates_SeveralTiersAndAKnownZero(t *testing.T) {
	both, byHand := closedTasks(1, "infra", "runtime"), closedTasks(1, "infra")
	byHand[0].AgentWorked = false
	got := NewEstimates(bson.NewObjectID(), append(both, byHand...), map[bson.ObjectID]Total{both[0].ID: {USD: 3}})
	require.Len(t, got, 2)
	assert.Equal(t, []int{2, 1}, []int{got[0].Known, got[1].Known}, "a task with two tiers counts in both")
	assert.InDelta(t, 1.5, got[0].MedianUSD, 1e-9, "a task no agent touched is a zero")
	assert.Zero(t, got[0].LeftOut)
	assert.Empty(t, NewEstimates(bson.NewObjectID(), closedTasks(3), nil), "no tier, no estimate")
}
