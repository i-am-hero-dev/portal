package tierdiff

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// fakeTemporal is a Temporal client that only starts workflows.
type fakeTemporal struct {
	client.Client
	err   error
	input []Input
}

//nolint:gocritic // the client.Client interface fixes this signature
func (f *fakeTemporal) ExecuteWorkflow(_ context.Context, _ client.StartWorkflowOptions, _ any, args ...any) (client.WorkflowRun, error) {
	f.input = append(f.input, args[0].(Input))
	return nil, f.err
}

// The hand-over is marked pending before the workflow starts, with the same
// generation the workflow carries.
func TestStarter_MarksPendingThenStarts(t *testing.T) {
	tiers, tc := &fakeTiers{applies: true, gatesOn: true}, &fakeTemporal{}
	s := NewStarter(tc, "q", tiers)
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-9"}
	ctx := tenant.Set(context.Background(), "u1")
	require.NoError(t, s.BeforeReview(ctx, task))
	require.Len(t, tiers.pending, 1)
	require.Empty(t, tc.input, "marked first, nothing started yet")
	require.NoError(t, s.OnReview(ctx, task))
	require.Len(t, tc.input, 1)
	assert.Equal(t, tiers.pending[0], tc.input[0].Gen)
}

// A workflow that cannot be started leaves the hand-over unavailable, not
// pending for good, and the error is returned.
func TestStarter_StartFailureRecordsUnavailable(t *testing.T) {
	tiers, tc := &fakeTiers{applies: true}, &fakeTemporal{err: errors.New("temporal down")}
	s := NewStarter(tc, "q", tiers)
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-9"}
	ctx := tenant.Set(context.Background(), "u1")
	require.NoError(t, s.BeforeReview(ctx, task))
	require.Error(t, s.OnReview(ctx, task))
	require.Len(t, tiers.got, 1)
	assert.NotEmpty(t, tiers.got[0].Unavailable)
}

// A project with no repo has no tier: nothing is marked and nothing starts.
func TestStarter_NoTierNoWork(t *testing.T) {
	tiers, tc := &fakeTiers{applies: false}, &fakeTemporal{}
	st := NewStarter(tc, "q", tiers)
	tk := &taskmodel.Task{ID: bson.NewObjectID()}
	require.NoError(t, st.BeforeReview(context.Background(), tk))
	require.NoError(t, st.OnReview(context.Background(), tk))
	assert.Empty(t, tiers.pending)
	assert.Empty(t, tc.input)
}

// With the gates on a pending mark that cannot be written refuses the move: the
// close gate must never be open for a task in review.
func TestStarter_GatesOnRefusesWhenTheMarkFails(t *testing.T) {
	tiers := &fakeTiers{applies: true, gatesOn: true, markErr: errors.New("mongo down")}
	s := NewStarter(&fakeTemporal{}, "q", tiers)
	err := s.BeforeReview(context.Background(), &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-9"})
	require.Error(t, err)
}

// With the gates off the same failure is logged and the move goes through, as
// it did before tiers existed.
func TestStarter_GatesOffLetsTheMoveThroughWhenTheMarkFails(t *testing.T) {
	tiers := &fakeTiers{applies: true, gatesOn: false, markErr: errors.New("mongo down")}
	s := NewStarter(&fakeTemporal{}, "q", tiers)
	require.NoError(t, s.BeforeReview(context.Background(), &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-9"}))
	assert.Empty(t, tiers.pending)
}

// A switch that cannot be read is not "off": the move is refused.
func TestStarter_UnreadableSwitchRefusesTheMove(t *testing.T) {
	tiers := &fakeTiers{applies: true, gatesErr: errors.New("mongo down")}
	s := NewStarter(&fakeTemporal{}, "q", tiers)
	require.Error(t, s.BeforeReview(context.Background(), &taskmodel.Task{ID: bson.NewObjectID()}))
}
