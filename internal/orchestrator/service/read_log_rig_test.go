package service_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/mocks"
	"iamhero.dev/internal/orchestrator/model"
	svcmocks "iamhero.dev/internal/orchestrator/service/mocks"
	runnermocks "iamhero.dev/internal/runner/mocks"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	runnersvc "iamhero.dev/internal/runner/service"
	"iamhero.dev/pkg/utc"
)

// logging is one run of the orchestrator with its log, and the session its computer
// sends. The session goes through the runner service, which cuts and masks it.
type logging struct {
	*world
	mu        sync.Mutex
	run       model.Run                  // what OpenLogs and OwnRun read
	calls     []runnermodel.SessionEvent // what SessionCalls reads
	whole     bool                       // what SessionCalls says: no hole up to the end
	published []runnermodel.SessionEvent // what the session store was given to keep
	written   []*model.Log               // the logs that SetSteps stored, in order
	write     func() error               // what SetSteps answers
	in        runnersvc.SessionEvents
	rn        *runnermodel.Runner
	seq       int64
}

func newLogging(t *testing.T) *logging {
	r := &logging{world: newWorld(t), run: model.Run{RunID: bson.NewObjectID(), Role: model.RoleOrchestrator, At: utc.Now(), Log: model.NewLog(nil)}}
	r.run.ProjectID = r.project
	r.rn = &runnermodel.Runner{ID: bson.NewObjectID(), TenantID: "alice", OwnerID: "alice"}
	runs, events, calls := runnermocks.NewRunStorage(t), svcmocks.NewRunEvents(t), mocks.NewCalls(t)
	a := mock.Anything
	runs.EXPECT().Get(a, "alice", r.run.RunID).Return(&runnermodel.Run{ID: r.run.RunID, TenantID: "alice", RunnerID: &r.rn.ID, State: "running", LeaseEpoch: 1, TaskID: bson.NewObjectID()}, nil).Maybe()
	events.EXPECT().Publish(a, a, a, a).RunAndReturn(func(_ context.Context, _ *runnermodel.Run, rows []runnermodel.SessionEvent, span runnermodel.SessionRange) (proto.SessionAck, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.published = append(r.published, rows...)
		return proto.SessionAck{}, nil
	}).Maybe()
	r.in = runnersvc.SessionEvents{Runs: runs, Store: events}
	calls.EXPECT().SessionCalls(a, a, a, a).RunAndReturn(func(context.Context, bson.ObjectID, int64, int64) ([]runnermodel.SessionEvent, bool, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		return slices.Clone(r.calls), r.whole, nil
	}).Maybe()
	r.cfg.Calls = calls
	r.logStore(r.cfg.Store.(*mocks.Store))
	r.build()
	return r
}

func (r *logging) logStore(store *mocks.Store) {
	a := mock.Anything
	stated := func() model.Run {
		r.mu.Lock()
		defer r.mu.Unlock()
		out, l := r.run, *r.run.Log
		out.Log = &l
		return out
	}
	store.ExpectedCalls = slices.DeleteFunc(store.ExpectedCalls, func(c *mock.Call) bool { return c.Method == "OpenLogs" })
	store.EXPECT().OpenLogs(a, a).RunAndReturn(func(context.Context, int) ([]orchestrator.OpenLog, error) {
		return []orchestrator.OpenLog{{TenantID: "alice", Run: stated()}}, nil
	}).Maybe()
	store.EXPECT().SetSteps(a, r.run.RunID, a).RunAndReturn(func(_ context.Context, _ bson.ObjectID, l *model.Log) error {
		if r.write != nil {
			if err := r.write(); err != nil {
				return err
			}
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		r.written = append(r.written, l)
		return nil
	}).Maybe()
	store.EXPECT().OwnRun(a, a, a).RunAndReturn(func(context.Context, bson.ObjectID, bson.ObjectID) (*model.Run, error) {
		run := stated()
		return &run, nil
	}).Maybe()
}

// hosted has the run go this way.
func (r *logging) hosted(res orchestrator.Result) {
	r.results = map[bson.ObjectID]orchestrator.Result{r.run.RunID: res}
}

// log is the last log that was stored, else the one the run has.
func (r *logging) log() *model.Log {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.written) == 0 {
		return r.run.Log
	}
	return r.written[len(r.written)-1]
}

func (r *logging) read() error { return r.svc.ReadLogs(r.ctx) }

// end is the end of the run, followed by a look at the logs.
func (r *logging) end() {
	r.mu.Lock()
	r.run.EndedAt = utc.Now()
	r.mu.Unlock()
	require.NoError(r.t, r.read())
}

// send sends events the way the computer of the run does.
func (r *logging) send(events ...agent.Event) {
	r.t.Helper()
	for i := range events {
		r.seq++
		events[i].Seq, events[i].Time = r.seq, utc.Now()
	}
	_, err := r.in.Ingest(proto.WithLeaseEpoch(r.ctx, 1), r.rn, r.run.RunID.Hex(), proto.SessionBatch{Events: events, LastSeq: r.seq})
	require.NoError(r.t, err)
}

// call is a tool call and its answer.
func (r *logging) call(tool string, in map[string]any, answer string, refused bool) {
	r.t.Helper()
	body, err := json.Marshal(in)
	require.NoError(r.t, err)
	id, before := fmt.Sprintf("call-%d", r.seq), len(r.published)
	r.send(
		agent.Event{Kind: agent.EventToolUse, Tool: &agent.ToolCall{ID: id, Name: "mcp__iamhero__" + tool, Input: body}},
		agent.Event{Kind: agent.EventToolResult, Tool: &agent.ToolCall{ID: id, Output: answer, IsError: refused}},
	)
	r.holds(r.published[before:]...)
}

// holds states that SessionCalls now reads these calls too.
func (r *logging) holds(rows ...runnermodel.SessionEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, rows...)
}

func (r *logging) exit() {
	r.send(agent.Event{Kind: agent.EventExited})
	r.whole = true
	r.end()
}
