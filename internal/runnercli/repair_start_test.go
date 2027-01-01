package runnercli

import (
	"cmp"
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runnercli/mocks"
)

// repairFake is a hub that answers the start of a repair run from a script and records
// the epochs it was asked under, the heartbeats and the ends.
type repairFake struct {
	mu      sync.Mutex
	answers []func() (string, error) // one per ask; the last one repeats
	epochs  []int64
	beats   int
	states  []string // of every report
	ends    []string
	cancel  bool // the heartbeat says that a cancel was asked
	onAsk   func()
	ended   string // the answer to RepairEnd, "ok" when empty
	// onReport is told the number of a report, under mu; its error is the answer.
	onReport func(n int) error
}

func (f *repairFake) report(_ context.Context, _ string, rep *proto.Report) (*proto.ReportReply, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.beats++
	f.states = append(f.states, rep.State)
	if f.onReport != nil {
		if err := f.onReport(f.beats); err != nil {
			return nil, err
		}
	}
	return &proto.ReportReply{Cancel: f.cancel}, nil
}

// mock is a hub that also takes the start and the end of a repair.
func (f *repairFake) mock(t *testing.T) Transport {
	t.Helper()
	repair := mocks.NewRepairHub(t)
	repair.EXPECT().RepairStart(mock.Anything, mock.Anything).RunAndReturn(f.repairStart).Maybe()
	repair.EXPECT().RepairEnd(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(f.repairEnd).Maybe()
	return struct {
		*mocks.Transport
		*mocks.RepairHub
	}{hubMock(t, hubScript{report: f.report}), repair}
}

func (f *repairFake) repairStart(ctx context.Context, _ string) (string, error) {
	f.mu.Lock()
	e, _ := proto.LeaseEpoch(ctx)
	f.epochs = append(f.epochs, e)
	next := f.answers[0]
	if len(f.answers) > 1 {
		f.answers = f.answers[1:]
	}
	on := f.onAsk
	f.mu.Unlock()
	if on != nil {
		on()
	}
	return next()
}

func (f *repairFake) repairEnd(_ context.Context, _, reason string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ends = append(f.ends, reason)
	return cmp.Or(f.ended, "ok"), nil
}

func answer(a string) func() (string, error) { return func() (string, error) { return a, nil } }

// launches records the calls of the launch hook.
type launches struct {
	mu   sync.Mutex
	runs []*proto.Run
}

func (l *launches) launch(_ context.Context, r *proto.Run) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.runs = append(l.runs, r)
	return nil
}

func repairRun() *proto.Run {
	return &proto.Run{ID: "6b3500000000000000000001", TaskKey: "DEMO-1", Mode: model.ModeAuto, Pipeline: model.RepairPipeline, LeaseEpoch: 3,
		Repair: &model.RepairRun{Repo: "acme/shop", PR: 7, Branch: "hero/DEMO-1", Head: "abc123"}}
}

func repairLoop(hub Transport, rec *launches) *Loop {
	return &Loop{Hub: hub, Cfg: &Config{DataDir: "/nonexistent"}, Log: zap.NewNop(), Beat: time.Millisecond, Repair: RepairHooks{Launch: rec.launch}}
}

// An ok after lost answers and errors calls the hook once, with the reserved identity, and
// every ask is under the epoch of the lease; heartbeats go on meanwhile.
func TestRepair_OkCallsTheHookOnce(t *testing.T) {
	t.Parallel()
	lost := func() (string, error) { time.Sleep(5 * time.Millisecond); return "", errors.New("connection reset") }
	hub := &repairFake{answers: []func() (string, error){lost, lost, answer("ok")}}
	rec := &launches{}
	l := repairLoop(hub.mock(t), rec)
	start := time.Now()
	require.NoError(t, l.repair(context.Background(), repairRun()))
	require.Len(t, rec.runs, 1)
	assert.Equal(t, &model.RepairRun{Repo: "acme/shop", PR: 7, Branch: "hero/DEMO-1", Head: "abc123"}, rec.runs[0].Repair)
	assert.Equal(t, []int64{3, 3, 3}, hub.epochs)
	assert.Positive(t, hub.beats)
	assert.Less(t, time.Since(start), 10*time.Second)
}

// refused and stale_lease call no hook and end nothing on the runner's side.
func TestRepair_RefusedAndStaleCallNoHook(t *testing.T) {
	for _, a := range []string{"refused", "stale_lease"} {
		hub := &repairFake{answers: []func() (string, error){answer(a)}}
		rec := &launches{}
		require.NoError(t, repairLoop(hub.mock(t), rec).repair(context.Background(), repairRun()))
		assert.Empty(t, rec.runs, a)
		assert.Empty(t, hub.ends, a)
	}
}

// A cancel seen in a heartbeat, or a shutdown, right as a late ok arrives: no hook.
func TestRepair_AStopBeforeTheHook(t *testing.T) {
	t.Run("cancel", func(t *testing.T) {
		hub := &repairFake{}
		hub.answers = []func() (string, error){func() (string, error) {
			hub.mu.Lock()
			hub.cancel = true
			hub.mu.Unlock()
			return "ok", nil
		}}
		rec := &launches{}
		l := repairLoop(hub.mock(t), rec)
		l.Beat = time.Hour // only the report after the ok can see the cancel
		require.NoError(t, l.repair(context.Background(), repairRun()))
		assert.Empty(t, rec.runs)
		assert.Equal(t, []string{model.RunPreparing, model.RunPreparing, model.RunExited, model.RunCleaned}, hub.states)
	})
	t.Run("shutdown", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		hub := &repairFake{answers: []func() (string, error){answer("ok")}, onAsk: cancel}
		rec := &launches{}
		require.NoError(t, repairLoop(hub.mock(t), rec).repair(ctx, repairRun()))
		assert.Empty(t, rec.runs)
	})
}

// The production launch starts no agent: it ends the run as failed under its lease.
func TestRepair_ProductionStartsNoAgent(t *testing.T) {
	hub := &repairFake{answers: []func() (string, error){answer("ok")}}
	l := &Loop{Hub: hub.mock(t), Cfg: &Config{DataDir: "/nonexistent"}, Log: zap.NewNop(), Beat: time.Millisecond}
	require.NoError(t, l.repair(context.Background(), repairRun()))
	assert.Equal(t, []string{notBuilt}, hub.ends)
}

// A repair run never takes the launch path of a task: start routes it to its own.
func TestRepair_StartRoutesTheRepairRun(t *testing.T) {
	hub := &repairFake{answers: []func() (string, error){answer("ok")}}
	rec := &launches{}
	l := repairLoop(hub.mock(t), rec)
	l.start(context.Background(), repairRun())
	l.wg.Wait()
	assert.Len(t, rec.runs, 1)
}

// Every runner announces the repair pipeline; an ordinary run carries no repair part.
func TestRepair_TheRunnerAnnouncesThePipeline(t *testing.T) {
	st := Status("v", &Config{DataDir: t.TempDir()}, nil, fakeDoctor(50, nil))
	assert.Contains(t, st.Pipelines, model.RepairPipeline)
	for _, p := range st.Pipelines {
		_, built := pipelines[p]
		assert.True(t, built || model.OnlyByHub(p), "%s: an ordinary run could pick it and nothing would run", p)
	}
	assert.Nil(t, (&proto.Run{ID: "x", Mode: model.ModeAuto}).Repair)
}

// A copy that cannot be prepared ends the run with the reason; the start is not asked.
func TestRepair_APrepareThatFailsEndsTheRun(t *testing.T) {
	hub := &repairFake{answers: []func() (string, error){answer("ok")}}
	rec := &launches{}
	l := repairLoop(hub.mock(t), rec)
	l.Repair.Prepare = func(context.Context, *proto.Run) error { return errors.New("clone failed") }
	require.NoError(t, l.repair(context.Background(), repairRun()))
	assert.Empty(t, rec.runs)
	assert.Empty(t, hub.epochs)
	require.Len(t, hub.ends, 1)
	assert.Contains(t, hub.ends[0], "clone failed")
}

// A refusal of the request and a revoked runner are not asked again; a hub limit is.
func TestRepair_FinalAnswersAreNotRetried(t *testing.T) {
	cases := map[string]struct {
		err   error
		final bool
	}{
		"invalid":  {&HubError{Status: 422}, true},
		"revoked":  {ErrRevoked, true},
		"gone":     {ErrRunGone, true},
		"limit":    {&HubError{Status: 429}, false},
		"timeout":  {&HubError{Status: 408}, false},
		"hub down": {&HubError{Status: 503}, false},
		"network":  {errors.New("reset"), false},
	}
	for name, c := range cases {
		assert.Equal(t, c.final, finalAsk(c.err), name)
	}
}
