package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// getStore returns one run (Get) and lists it (ListByTask); other methods
// panic on the nil embedded interface.
type getStore struct {
	runner.RunStorage
	run *model.Run
}

func (g getStore) Get(_ context.Context, tenantID string, id bson.ObjectID) (*model.Run, error) {
	if g.run == nil || g.run.TenantID != tenantID || g.run.ID != id {
		return nil, runner.ErrRunNotFound
	}
	return g.run, nil
}

func (g getStore) ListByTask(context.Context, bson.ObjectID, int64) ([]*model.Run, error) {
	return []*model.Run{g.run}, nil
}

type logRecorder struct {
	runner.RunLogStorage
	text    string
	replace bool
	calls   int
}

func (l *logRecorder) Append(_ context.Context, _ string, _, _ bson.ObjectID, text string, replace bool, _ time.Time) error {
	l.text, l.replace = text, replace
	l.calls++
	return nil
}

func (l *logRecorder) Get(context.Context, string, bson.ObjectID) (*model.RunLog, error) {
	return nil, runner.ErrNoRunLog
}

type allowN struct{ left int }

func (a *allowN) Allow(context.Context, string, int64, time.Duration) (bool, error) {
	a.left--
	return a.left >= 0, nil
}

type pushRecorder struct{ pushed []string }

func (p *pushRecorder) RunLogChanged(_, taskID string) { p.pushed = append(p.pushed, taskID) }

func logEnv(t *testing.T, rate int) (*RunLogs, *logRecorder, *pushRecorder, *model.Runner, *model.Run) {
	t.Helper()
	rn := &model.Runner{ID: bson.NewObjectID(), TenantID: "alice"}
	r := &model.Run{ID: bson.NewObjectID(), TenantID: "alice", TaskID: bson.NewObjectID(), RunnerID: &rn.ID, State: model.RunRunning}
	rec, push := &logRecorder{}, &pushRecorder{}
	s := NewRunLogs(rec, getStore{run: r}, oneTask{&taskmodel.Task{}}, &allowN{left: rate}, zap.NewNop())
	s.SetNotifier(push)
	return s, rec, push, rn, r
}

func TestRunLogs_Append_OnlyTheRunnersOwnLiveRun(t *testing.T) {
	ctx := context.Background()
	s, rec, push, rn, r := logEnv(t, 100)

	require.NoError(t, s.Append(ctx, rn, r.ID.Hex(), []byte("hello\n"), false))
	require.Equal(t, "hello\n", rec.text)
	require.Equal(t, []string{r.TaskID.Hex()}, push.pushed, "open task pages are told")

	other := &model.Runner{ID: bson.NewObjectID(), TenantID: "alice"}
	require.ErrorIs(t, s.Append(ctx, other, r.ID.Hex(), []byte("x"), false), runner.ErrRunNotFound, "another runner's run")
	foreign := &model.Runner{ID: rn.ID, TenantID: "bob"}
	require.ErrorIs(t, s.Append(ctx, foreign, r.ID.Hex(), []byte("x"), false), runner.ErrRunNotFound, "another tenant's run")
	require.ErrorIs(t, s.Append(ctx, rn, "not-an-id", []byte("x"), false), runner.ErrRunNotFound)
	require.Equal(t, 1, rec.calls, "nothing was stored for the refused ones")

	r.State = model.RunCleaned
	require.ErrorIs(t, s.Append(ctx, rn, r.ID.Hex(), []byte("late"), false), runner.ErrRunNotFound, "a finished run takes no more output")
	r.State = model.RunExited
	require.NoError(t, s.Append(ctx, rn, r.ID.Hex(), []byte("last words"), false), "the final flush comes while the run is exited")
}

func TestRunLogs_Append_SizeCapAndRate(t *testing.T) {
	ctx := context.Background()
	s, rec, _, rn, r := logEnv(t, 2)

	big := []byte(strings.Repeat("a", proto.MaxLogChunk+1))
	err := s.Append(ctx, rn, r.ID.Hex(), big, false)
	require.ErrorIs(t, err, runner.ErrLogTooLarge)
	require.Equal(t, 422, errx.HTTPStatus(err))
	require.NoError(t, s.Append(ctx, rn, r.ID.Hex(), []byte(strings.Repeat("a", proto.MaxLogChunk)), false), "exactly the cap is fine")

	require.NoError(t, s.Append(ctx, rn, r.ID.Hex(), []byte("b"), false))
	require.ErrorIs(t, s.Append(ctx, rn, r.ID.Hex(), []byte("c"), false), runner.ErrRateLimited, "the third post in the window")
	require.Equal(t, 2, rec.calls)
}

func TestRunLogs_Append_SanitizesWhatItStores(t *testing.T) {
	ctx := context.Background()
	s, rec, _, rn, r := logEnv(t, 100)
	require.NoError(t, s.Append(ctx, rn, r.ID.Hex(), []byte("ok\x00\x1b[31mred\x1b[0m\r\nbad \xff byte\ttab"), false))
	require.Equal(t, "ok[31mred[0m\nbad � byte\ttab", rec.text, "NUL, ESC and CR gone; invalid UTF-8 replaced; newline and tab kept")

	require.NoError(t, s.Append(ctx, rn, r.ID.Hex(), []byte("\x00\x00"), false))
	require.Equal(t, 1, rec.calls, "only controls: nothing to append is not stored")
}

func TestRunLogs_Tail_NoLogIsNotAnError(t *testing.T) {
	s, _, _, _, r := logEnv(t, 1)
	run, l, err := s.Tail(context.Background(), r.TaskID)
	require.NoError(t, err)
	require.Equal(t, r.ID, run.ID)
	require.Nil(t, l)
}
