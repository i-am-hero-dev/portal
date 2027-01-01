package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"github.com/stretchr/testify/mock"
	spendmocks "iamhero.dev/internal/spend/mocks"
	spendmodel "iamhero.dev/internal/spend/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestTaskEstimate(t *testing.T) {
	at := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	stored := []spendmodel.Estimate{
		{Tier: "docs", Known: 5, MedianUSD: 0, P75USD: 2, LeftOut: 1, CountedAt: at, Tasks: []spendmodel.EstimateTask{{Key: "DEMO-1"}}},
		{Tier: "fix", Known: 4, MedianUSD: 3, LeftOut: 2},
	}
	var asked []string
	var failure error
	st := spendmocks.NewEstimateReader(t)
	st.EXPECT().Estimates(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ bson.ObjectID, tiers []string, _ int) ([]spendmodel.Estimate, error) {
			asked = append(asked, tiers...)
			return stored, failure
		})
	srv := &Server{cfg: Config{Estimates: st, Logger: zap.NewNop()}}
	open := &taskmodel.Task{Status: taskmodel.StatusTodo}
	tier := &TaskTierView{Effective: []string{"docs", "fix", "gone"}, NotInSet: []string{"gone"}}

	out, err := json.Marshal(srv.taskEstimate(t.Context(), open, tier, true))
	require.NoError(t, err)
	assert.JSONEq(t, `[
		{"tier":"docs","enough":true,"median_usd":0,"p25_usd":0,"p75_usd":2,"done_tasks":5,"left_out":1,"task_keys":["DEMO-1"],"counted_at":"2026-12-20T10:00:00Z"},
		{"tier":"fix","enough":false,"done_tasks":4,"left_out":2}]`, string(out), "a zero is a number, too few tasks give none")
	assert.Equal(t, []string{"docs", "fix"}, asked)

	assert.Empty(t, srv.taskEstimate(t.Context(), open, tier, false)[0].TaskKeys, "a run token sees only its own task")
	assert.Nil(t, srv.taskEstimate(t.Context(), &taskmodel.Task{Status: taskmodel.StatusDone}, tier, true))
	assert.Nil(t, srv.taskEstimate(t.Context(), open, nil, true))
	failure = errors.New("db down")
	assert.Nil(t, srv.taskEstimate(t.Context(), open, tier, true))
}
