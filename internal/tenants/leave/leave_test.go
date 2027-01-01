package leave

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
	"go.uber.org/zap"

	"iamhero.dev/internal/tenants/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// world is everything a cleanup touches.
type world struct {
	rows  []model.Member
	calls []string
	fail  string
}

func (w *world) Leaving(context.Context) ([]model.Member, error) { return w.rows, nil }

func (w *world) LeavingOne(_ context.Context, tenantID, userID bson.ObjectID) (*model.Member, error) {
	for i := range w.rows {
		if w.rows[i].TenantID == tenantID && w.rows[i].UserID == userID {
			return &w.rows[i], nil
		}
	}
	return nil, errx.NotFound("no such row")
}

func (w *world) Forget(_ context.Context, id bson.ObjectID) error {
	w.calls = append(w.calls, "forget "+id.Hex())
	return nil
}

func (w *world) note(what, tenantID, person string) (int, error) {
	w.calls = append(w.calls, what+" "+tenantID+" "+person)
	if w.fail == what {
		return 0, errors.New("down")
	}
	return 1, nil
}

func (w *world) RevokePerson(_ context.Context, tenantID, userID string, _ time.Time) (int, error) {
	return w.note("keys", tenantID, userID)
}

func (w *world) RevokeAll(ctx context.Context, _ time.Time) (int, error) {
	return w.note("machines", tenant.Get(ctx), actor.Owner(ctx))
}

func (w *world) LetGo(ctx context.Context, person string) (released, unassigned int, err error) {
	n, err := w.note("tasks", tenant.Get(ctx), person)
	return n, n, err
}

func (w *world) Disconnect(_ context.Context, tenantID, person string) (int, error) {
	return w.note("github", tenantID, person)
}

func (w *world) ForgetPerson(ctx context.Context, person string) error {
	_, err := w.note("defaults", tenant.Get(ctx), person)
	return err
}

func (w *world) cleaner() *Cleaner {
	return &Cleaner{Rows: w, Keys: w, Machines: w, Tasks: w, GitHub: w, Defaults: w, Log: zap.NewNop(), Now: utc.Now,
		EndRuns: func(ctx context.Context) (int, error) { return w.note("runs", tenant.Get(ctx), actor.Owner(ctx)) }}
}

func TestCleaner(t *testing.T) {
	row := model.Member{ID: bson.NewObjectID(), TenantID: bson.NewObjectID(), UserID: bson.NewObjectID()}
	in := Input{TenantID: row.TenantID.Hex(), UserID: row.UserID.Hex()}
	who := " " + in.TenantID + " " + in.UserID
	all := []string{"keys" + who, "machines" + who, "runs" + who, "tasks" + who, "github" + who, "defaults" + who}

	w := &world{rows: []model.Member{row}}
	require.NoError(t, w.cleaner().Clean(t.Context(), in))
	require.Equal(t, all, w.calls)

	for _, part := range []string{"keys", "machines", "runs", "tasks", "github", "defaults"} {
		w = &world{rows: []model.Member{row}, fail: part}
		require.Error(t, w.cleaner().Clean(t.Context(), in), "%s: it is tried again", part)
		require.Equal(t, all, w.calls, "%s: one that fails does not hold up the others", part)
	}

	w = &world{rows: []model.Member{row}}
	require.NoError(t, w.cleaner().Forget(t.Context(), in))
	require.Equal(t, []string{"forget " + row.ID.Hex()}, w.calls)

	w = &world{}
	require.NoError(t, w.cleaner().Clean(t.Context(), in))
	require.NoError(t, w.cleaner().Forget(t.Context(), in))
	require.Empty(t, w.calls, "a person who joined again keeps everything")
	require.Error(t, w.cleaner().Clean(t.Context(), Input{TenantID: "x", UserID: "y"}))
}

func TestWorkflow_CleansTwiceAndThenForgets(t *testing.T) {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()
	in := Input{TenantID: "team", UserID: "bob"}
	var calls []string
	var at []time.Time
	add := func(name string, failFirst int) {
		env.RegisterActivityWithOptions(func(_ context.Context, got Input) error {
			if failFirst--; failFirst >= 0 {
				return errors.New("the database is away")
			}
			if got != in {
				return errors.New("another person")
			}
			calls, at = append(calls, name), append(at, env.Now())
			return nil
		}, activity.RegisterOptions{Name: name})
	}
	add(cleanName, 6)
	add(forgetName, 0)
	env.ExecuteWorkflow(Workflow, in)
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError(), "it never gives up")
	require.Equal(t, []string{cleanName, cleanName, forgetName}, calls)
	require.GreaterOrEqual(t, at[1].Sub(at[0]), settle)
}

func TestSweep_StartsEveryOneThatIsLeft(t *testing.T) {
	a, b := model.Member{TenantID: bson.NewObjectID(), UserID: bson.NewObjectID()}, model.Member{TenantID: bson.NewObjectID(), UserID: bson.NewObjectID()}
	var got []Input
	err := Sweep(t.Context(), &world{rows: []model.Member{a, b}}, func(_ context.Context, in Input) error {
		got = append(got, in)
		return errors.New("Temporal is away")
	})
	require.Error(t, err)
	require.Equal(t, []Input{{a.TenantID.Hex(), a.UserID.Hex()}, {b.TenantID.Hex(), b.UserID.Hex()}}, got)
}
