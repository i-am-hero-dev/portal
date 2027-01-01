package runnercli

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runnercli/mocks"
)

// trainHub has test jobs beside the runs of scriptHub. Like the hub it gives a
// machine one job of a kind at a time.
type trainHub struct {
	scriptHub
	jobs  []*proto.TestJob
	busy  map[string]string // job id -> kind
	asked int
	most  int // jobs that ran at once
	ended map[string]*proto.TestReport
	lost  func(id string) bool // the hub gave this job to another machine
	deaf  bool                 // reports do not get through, asking for a job does
	asks  func()               // the runner asks for a job
	// again has the jobs that were given out, when a test needs that one which is given
	// back is given out again, as the hub does; nil: it is stored in ended.
	again map[string]*proto.TestJob
	backs int // jobs that came back this way
}

var errDeaf = errors.New("no route to the hub")

// mock is the hub of the jobs: the runs of scriptHub and a TestHub beside them.
func (h *trainHub) mock(t *testing.T) Transport {
	t.Helper()
	jobs := mocks.NewTestHub(t)
	jobs.EXPECT().LeaseTest(mock.Anything).RunAndReturn(h.leaseTest).Maybe()
	jobs.EXPECT().ReportTest(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(h.reportTest).Maybe()
	return struct {
		*mocks.Transport
		*mocks.TestHub
	}{h.scriptHub.mock(t), jobs}
}

func (h *trainHub) leaseTest(ctx context.Context) (*proto.TestJob, error) {
	if h.asks != nil {
		h.asks()
	}
	h.mu.Lock()
	h.asked++
	for i, j := range h.jobs {
		free := true
		for _, kind := range h.busy {
			free = free && kind != j.Kind
		}
		if free {
			h.jobs = append(append([]*proto.TestJob{}, h.jobs[:i]...), h.jobs[i+1:]...)
			h.busy[j.ID] = j.Kind
			if h.again != nil {
				h.again[j.ID] = j
			}
			h.most = max(h.most, len(h.busy))
			h.mu.Unlock()
			return j, nil
		}
	}
	h.mu.Unlock()
	sleepCtx(ctx, 5*time.Millisecond)
	return nil, nil
}

func (h *trainHub) reportTest(_ context.Context, id string, r *proto.TestReport) error {
	defer h.tell()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.deaf {
		return errDeaf
	}
	if h.lost != nil && h.lost(id) {
		return ErrRunGone
	}
	if r.State == proto.TestRunning {
		return nil
	}
	delete(h.busy, id)
	if j := h.again[id]; j != nil && r.State == proto.TestWaiting {
		next := *j
		next.Lease++
		h.jobs, h.backs = append(h.jobs, &next), h.backs+1
		return nil
	}
	h.ended[id] = r
	return nil
}

func (h *trainHub) result(id string) *proto.TestReport {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.ended[id]
}

func trainOf(jobs ...*proto.TestJob) *trainHub {
	return &trainHub{scriptHub: scriptHub{folders: map[string]bool{}}, jobs: jobs, busy: map[string]string{}, ended: map[string]*proto.TestReport{}}
}

// jobIDStart differs in each test binary: the end of a job stops what carries its id, also
// the job of another run of these tests on this computer. Tests that run side by side take
// other numbers for the same reason.
var jobIDStart = bson.NewObjectID().Hex()[:23]

func jobID(n string) string { return jobIDStart + n }

func testJob(n, kind, sha, command string) *proto.TestJob {
	return &proto.TestJob{ID: jobID(n), Lease: 1, Repo: "alice/portal", SHA: sha, Kind: kind, Command: command, LimitSeconds: 60}
}

// jobLoop asks for jobs. It cannot run their commands.
func jobLoop(t *testing.T, h *trainHub, checkout string) *Loop {
	t.Helper()
	if h == nil { // a loop that is not asked for jobs
		h = trainOf()
	}
	l := newLoop(t, h.mock(t))
	l.Cfg.TestJobs, l.Cfg.Repos = true, map[string]string{"alice/portal": checkout}
	return l
}

func runTrain(t *testing.T, l *Loop) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); l.testJobs(ctx) }()
	stop = sync.OnceFunc(func() { cancel(); <-done })
	t.Cleanup(stop)
	return stop
}

func waitUntil(t *testing.T, cond func() bool, what string) {
	t.Helper()
	require.Eventually(t, cond, 30*time.Second, 5*time.Millisecond, what)
}

func TestTestJobs_OnlyWhenTheOwnerTurnedThemOn(t *testing.T) {
	h := trainOf(testJob("1", "unit", strings.Repeat("ab", 20), "true"))
	l := newLoop(t, h.mock(t))
	l.testJobs(context.Background()) // returns at once
	assert.Zero(t, h.asked)
	assert.False(t, Status("1", l.Cfg, nil, l.Doctor).TestJobs)
	l.Cfg.TestJobs = true
	assert.True(t, Status("1", l.Cfg, nil, l.Doctor).TestJobs)
}
