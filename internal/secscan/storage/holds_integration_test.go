//go:build integration

package storage

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/pkg/faults"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Only a secret that a rule found starts to hold, and only with the insert that stores it.
func TestMongo_WhichFindingsStartToHold(t *testing.T) {
	ctx, s, project := open(t)
	at := utc.Now().Truncate(time.Millisecond)
	var in []model.Finding
	for i, rule := range []string{"secret", "exec", "webhook", "inline-script", "templ-raw", "new-rule", "secret"} {
		f := finding(project, i+1, at)
		f.Rule = rule
		in = append(in, f)
	}
	in[6].Model = "claude"
	_, err := s.findings.InsertOne(ctx, bson.D{{Key: "_id", Value: bson.NewObjectID()}, {Key: fieldTenant, Value: "alice"}, {Key: fieldProject, Value: project},
		{Key: fieldRepo, Value: repo}, {Key: fieldRule, Value: "secret"}, {Key: fieldPathID, Value: "p1"}, {Key: fieldSHA, Value: "a1b2c3d4"}, {Key: "line", Value: 9},
		{Key: fieldWaits, Value: true}})
	require.NoError(t, err) // stored before this change, still waiting for its task
	old := finding(project, 9, at)
	require.NoError(t, s.AddFindings(ctx, append(in, old)), "and found again")

	all, _, err := s.Findings(ctx, project, 20)
	require.NoError(t, err)
	for _, f := range all {
		want := ""
		if f.Line == 1 {
			want = model.HoldPending
		}
		assert.Equal(t, want, f.Hold, "line %d", f.Line)
	}
	got, err := s.HoldQueue(ctx, model.HoldPending, 10)
	require.NoError(t, err)
	assert.Empty(t, got, "it waits for its task")
}

// The one looked at longest ago comes first, of every tenant; a write needs the state
// that the writer read and the tenant of the finding.
func TestMongo_TheQueuesAndTheirWrites(t *testing.T) {
	ctx, s, project := open(t)
	bob := tenant.Set(ctx, "bob")
	at := utc.Now().Truncate(time.Millisecond)
	require.NoError(t, s.AddFindings(ctx, []model.Finding{finding(project, 1, at.Add(-time.Hour)), finding(project, 2, at.Add(-time.Minute))}))
	require.NoError(t, s.AddFindings(bob, []model.Finding{finding(project, 1, at.Add(-30*time.Minute))}))
	_, err := s.findings.UpdateMany(ctx, bson.D{}, bson.D{{Key: "$unset", Value: bson.D{{Key: fieldWaits, Value: ""}}}})
	require.NoError(t, err)
	queue := func(state string) (lines []int, tenants []string, ids []bson.ObjectID) {
		got, err := s.HoldQueue(ctx, state, 10)
		require.NoError(t, err)
		for _, f := range got {
			lines, tenants, ids = append(lines, f.Line), append(tenants, f.TenantID), append(ids, f.ID)
		}
		return lines, tenants, ids
	}
	_, tenants, ids := queue(model.HoldPending)
	require.Equal(t, []string{"alice", "bob", "alice"}, tenants)
	require.NoError(t, s.LookedAtHold(ctx, ids[0], model.HoldPending, at))
	lines, tenants, _ := queue(model.HoldPending)
	assert.Equal(t, []string{"bob", "alice", "alice"}, tenants)
	assert.Equal(t, []int{1, 2, 1}, lines)

	won, err := s.DecideHold(bob, ids[0], model.HoldPending, model.HoldLive, nil)
	require.NoError(t, err)
	assert.False(t, won, "another tenant")
	won, err = s.DecideHold(ctx, ids[0], model.HoldPending, model.HoldHolding, nil)
	require.NoError(t, err)
	assert.True(t, won)
	for _, to := range []string{model.HoldLive, model.HoldUnknown, model.HoldHolding} {
		won, err = s.DecideHold(ctx, ids[0], model.HoldPending, to, nil)
		require.NoError(t, err)
		assert.False(t, won, to)
	}
	require.NoError(t, s.LookedAtHold(ctx, ids[0], model.HoldPending, at.Add(time.Hour)))
	got, err := s.HoldQueue(ctx, model.HoldHolding, 10)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.True(t, got[0].HoldLookAt.Equal(at), "the loser writes no time of a look")
}

func TestMongo_ADecisionWhoseAnswerWasLost(t *testing.T) {
	ctx, s, project := open(t)
	require.NoError(t, s.AddFindings(ctx, []model.Finding{finding(project, 1, utc.Now())}))
	_, err := s.findings.UpdateMany(ctx, bson.D{}, bson.D{{Key: "$unset", Value: bson.D{{Key: fieldWaits, Value: ""}}}})
	require.NoError(t, err)
	pending, err := s.HoldQueue(ctx, model.HoldPending, 10)
	require.NoError(t, err)
	f, db := faulty(t, s)
	db.Fail(s.findings.Name(), 1)
	_, err = f.DecideHold(ctx, pending[0].ID, model.HoldPending, model.HoldHolding, nil)
	require.ErrorIs(t, err, faults.ErrInjected)
	db.LoseAnswer(s.findings.Name(), 1)
	_, err = f.DecideHold(ctx, pending[0].ID, model.HoldPending, model.HoldHolding, nil)
	require.Error(t, err)
	holding, err := s.HoldQueue(ctx, model.HoldHolding, 10)
	require.NoError(t, err)
	assert.Len(t, holding, 1, "the next pass finds it decided")
}

// Whichever decision comes first stands; only a holding one can get a mark.
func TestMongo_BothOrdersOfTwoDecisions(t *testing.T) {
	for name, order := range map[string][2]string{
		"holding, then live":    {model.HoldHolding, model.HoldLive},
		"holding, then unknown": {model.HoldHolding, model.HoldUnknown},
		"live, then holding":    {model.HoldLive, model.HoldHolding},
		"unknown, then holding": {model.HoldUnknown, model.HoldHolding},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, s, project := open(t)
			require.NoError(t, s.AddFindings(ctx, []model.Finding{finding(project, 1, utc.Now().Truncate(time.Millisecond))}))
			stored := func() model.Finding {
				all, _, err := s.Findings(ctx, project, 1)
				require.NoError(t, err)
				require.Len(t, all, 1)
				return all[0]
			}
			before := stored()
			won, err := s.DecideHold(ctx, before.ID, model.HoldPending, order[0], nil)
			require.NoError(t, err)
			require.True(t, won)
			won, err = s.DecideHold(ctx, before.ID, model.HoldPending, order[1], nil)
			require.NoError(t, err)
			assert.False(t, won)
			require.NoError(t, s.LookedAtHold(ctx, before.ID, model.HoldPending, utc.Now().Add(time.Hour)))
			after := stored()
			assert.Equal(t, order[0], after.Hold)
			assert.Equal(t, before.HoldLookAt, after.HoldLookAt, "the loser writes no time of a look")

			mark := bson.NewObjectID()
			won, err = s.DecideHold(ctx, before.ID, model.HoldHolding, model.Held, &mark)
			require.NoError(t, err)
			assert.Equal(t, order[0] == model.HoldHolding, won)
			assert.Equal(t, order[0] == model.HoldHolding, stored().HoldID != nil)
		})
	}
}
