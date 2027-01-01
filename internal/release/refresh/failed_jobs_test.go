package refresh_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/release"
	releasemocks "iamhero.dev/internal/release/mocks"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/internal/release/refresh"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// ciLog is a run with two failing Go tests and one failing browser test.
const ciLog = "2026-01-02T03:04:05.1Z --- FAIL: TestCart (0.10s)\n2026-01-02T03:04:05.1Z     cart_test.go:12: got 1\n" +
	"2026-01-02T03:04:05.1Z --- FAIL: TestTotal (0.10s)\n2026-01-02T03:04:05.1Z     total_test.go:7: got 2\n2026-01-02T03:04:05.1Z FAIL\tacme.example/shop\t0.2s\n" +
	"2026-01-02T03:04:05.1Z   1) [signed-in] › tests/cart.spec.ts:9:5 › the cart keeps its items \n2026-01-02T03:04:05.1Z     Error: the list is empty\n" +
	"2026-01-02T03:04:05.1Z   1 failed\n2026-01-02T03:04:05.1Z     [signed-in] › tests/cart.spec.ts:9:5 › the cart keeps its items \n"

// failedJob is the check "tests" of a that ended, with the job 7: the step that the
// service saves and the read of its log that it starts. start fails that read.
func failedJob(t *testing.T, conclusion string, when time.Time, start error) (model.Step, []release.JobLog, []model.Step) {
	t.Helper()
	l := lineAt("0")
	l.Heads = []string{sha("a")}
	s := newSite(t, records{line: stored{l}})
	var asked []release.JobLog
	var unread []model.Step
	s.cfg.ReadLog = func(_ context.Context, in *release.JobLog) error { asked = append(asked, *in); return start }
	s.build("")
	if start != nil {
		s.steps.EXPECT().LogRead(mock.Anything, mock.Anything, mock.Anything).
			Run(func(_ context.Context, st *model.Step, now time.Time) {
				assert.WithinDuration(t, when, now, 30*time.Second)
				unread = append(unread, *st)
			}).Return(nil).Once()
	}
	saved := finishedJob(t, s, conclusion, when)
	require.Len(t, saved, 1)
	return saved[0], asked, unread
}

// logReader is the activity that reads the log of the job, writes to steps and counts in
// changed how often it wakes the pages.
func logReader(t *testing.T, steps release.Steps, changed *int) *refresh.Activity {
	logs := releasemocks.NewJobLogs(t)
	// One test leaves the tenant out: GitHub is asked before the write refuses it.
	tenantID := mock.MatchedBy(func(id string) bool { return id == "alice" || id == "" })
	logs.EXPECT().JobLog(mock.Anything, tenantID, project, "Acme/App", int64(7)).
		RunAndReturn(func(context.Context, string, bson.ObjectID, string, int64) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(ciLog)), nil
		}).Maybe()
	return &refresh.Activity{Steps: steps, Logs: logs, Log: zap.NewNop(),
		Changed: func(context.Context, string, bson.ObjectID) { *changed++ }}
}

func TestCheckFinished_TheLogIsReadAndThenTold(t *testing.T) {
	now := utc.Now()
	got, asked, _ := failedJob(t, "failure", now, nil)
	require.Len(t, asked, 1)
	assert.Equal(t, []any{"alice", int64(7), "tests"}, []any{asked[0].TenantID, asked[0].Job, asked[0].Name})
	assert.Equal(t, model.LogReading, got.Log)
	assert.WithinDuration(t, now.Add(model.LogWait), got.SeenAt, 30*time.Second)

	var read []model.Step
	steps := releasemocks.NewSteps(t)
	steps.EXPECT().LogRead(mock.Anything, mock.Anything, mock.Anything).
		Run(func(_ context.Context, st *model.Step, told time.Time) {
			assert.WithinDuration(t, now, told, 30*time.Second, "it is told now")
			read = append(read, *st)
		}).Return(nil).Twice()
	changed := 0
	act := logReader(t, steps, &changed)
	for range 2 { // the answer of the first write is lost
		require.NoError(t, act.ReadLog(context.Background(), asked[0]))
	}
	assert.Equal(t, 2, changed)
	for _, st := range read {
		assert.Equal(t, []any{model.LogRead, sha("a"), "tests", now}, []any{st.Log, st.SHA, st.Name, st.At})
		assert.Equal(t, []model.Failure{
			{Test: "TestCart in acme.example/shop", Error: "cart_test.go:12: got 1"},
			{Test: "TestTotal in acme.example/shop", Error: "total_test.go:7: got 2"},
			{Test: "[signed-in] › tests/cart.spec.ts:9:5 › the cart keeps its items", Error: "Error: the list is empty"},
		}, st.Failures)
	}

	passedRun, none, _ := failedJob(t, "success", now.Add(time.Minute), nil)
	assert.Empty(t, passedRun.Failures)
	assert.Empty(t, passedRun.Log)
	assert.Empty(t, none)
}

func TestCheckFinished_AReadThatDoesNotStart(t *testing.T) {
	_, _, unread := failedJob(t, "failure", utc.Now(), errors.New("no Temporal"))
	require.Len(t, unread, 1)
	assert.Equal(t, model.LogUnread, unread[0].Log)
}

// The input of an activity can lack the tenant: the storage refuses it, the activity
// returns that and wakes nobody.
func TestLogRead_WithoutATenant(t *testing.T) {
	_, asked, _ := failedJob(t, "failure", utc.Now(), nil)
	in := asked[0]
	in.TenantID = ""
	steps := releasemocks.NewSteps(t)
	nobody := mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == "" })
	steps.EXPECT().LogRead(nobody, mock.Anything, mock.Anything).Return(errx.Unauthorized("no tenant in the context")).Twice()
	changed := 0
	act := logReader(t, steps, &changed)
	require.ErrorContains(t, act.ReadLog(context.Background(), in), "no tenant")
	require.ErrorContains(t, act.LogUnread(context.Background(), in), "no tenant")
	assert.Zero(t, changed)
}

// The log of an older run is written for that run alone, so the storage leaves a newer
// one as it is.
func TestLogRead_OfAnOlderRun(t *testing.T) {
	now := utc.Now()
	_, asked, _ := failedJob(t, "failure", now, nil)
	steps := releasemocks.NewSteps(t)
	steps.EXPECT().LogRead(mock.Anything, mock.MatchedBy(func(st *model.Step) bool { return st.At.Equal(now) }), mock.Anything).Return(nil).Once()
	changed := 0
	require.NoError(t, logReader(t, steps, &changed).ReadLog(context.Background(), asked[0]))
}

// finishedJob tells the service that the job 7 ended and returns what it saves.
func finishedJob(t *testing.T, s *site, conclusion string, when time.Time) []model.Step {
	t.Helper()
	var saved []model.Step
	s.steps.EXPECT().Save(mock.Anything, mock.Anything).Run(func(_ context.Context, st *model.Step) { saved = append(saved, *st) }).Return(nil).Once()
	require.NoError(t, s.svc.CheckFinished(alice(), project, &delivery.CheckRun{
		Repo: "Acme/App", Name: "tests", SHA: sha("a"), Conclusion: conclusion, URL: "https://github.com/acme/app/actions/runs/1/job/7", At: when,
	}))
	return saved
}
