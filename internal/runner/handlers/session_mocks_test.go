package handlers_test

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	auditmodel "iamhero.dev/internal/audit/model"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// sessionMocks are the stores of a session page. They give back what the test
// put into them; the rules of the real stores are tested in the storage package.
type sessionMocks struct {
	mu        sync.Mutex
	publish   *svcmocks.SessionStore
	commands  *svcmocks.CommandStore
	approvals *svcmocks.ApprovalStore
	view      *svcmocks.SessionViewStore
	machines  *svcmocks.SessionRunners

	project bson.ObjectID
	// What the calls must be about.
	runID, machineID bson.ObjectID
	epoch            int64
	after            *int64

	spans   []model.SessionRange   // of the published batches
	rows    []model.SessionEvent   // published, oldest first
	sent    []proto.SessionCommand // what people sent
	open    bool                   // the runner opened the command list
	history *model.SessionPage     // nil: all the published rows
	machine *model.Runner          // nil: a machine that is online
	refusal string                 // the answer to the next command
	audits  []*auditmodel.Audit    // copied to the account's log
	tenants []string               // the tenant of each of them
}

func newSessionMocks(t *testing.T) *sessionMocks {
	t.Helper()
	m := &sessionMocks{
		publish: svcmocks.NewSessionStore(t), commands: svcmocks.NewCommandStore(t), approvals: svcmocks.NewApprovalStore(t),
		view: svcmocks.NewSessionViewStore(t), machines: svcmocks.NewSessionRunners(t), project: bson.NewObjectID(), open: true, epoch: 1,
	}
	m.publish.EXPECT().Publish(m.underLease(), m.theRun(), mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ *model.Run, rows []model.SessionEvent, span model.SessionRange) (proto.SessionAck, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.rows, m.spans = append(m.rows, rows...), append(m.spans, span)
			return proto.SessionAck{Confirmed: span.Last}, nil
		}).Maybe()
	m.view.EXPECT().SessionPage(forAlice(), m.theRun(), service.SessionWindow, m.theAfter()).RunAndReturn(
		func(context.Context, *model.Run, int, *int64) (model.SessionPage, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.history != nil {
				p := *m.history
				p.Rows = slices.Clone(p.Rows)
				return p, nil
			}
			p := model.SessionPage{Rows: slices.Clone(m.rows)}
			if n := len(p.Rows); n > 0 {
				p.Cursor, p.Start = p.Rows[n-1].Seq, p.Rows[0].Seq
			}
			return p, nil
		}).Maybe()
	sent := func(context.Context, *model.Run) ([]proto.SessionCommand, bool, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		return slices.Clone(m.sent), m.open, nil
	}
	m.view.EXPECT().SentCommands(forAlice(), m.theRun()).RunAndReturn(sent).Maybe()
	m.commands.EXPECT().SentCommands(forAlice(), m.theRun()).RunAndReturn(sent).Maybe()
	m.machines.EXPECT().FindByID(forAlice(), m.theMachine()).RunAndReturn(func(_ context.Context, id bson.ObjectID) (*model.Runner, error) {
		if m.machine != nil {
			return m.machine, nil
		}
		now := utc.Now()
		return &model.Runner{ID: id, TenantID: "alice", LastSeenAt: &now}, nil
	}).Maybe()
	m.machines.EXPECT().FindActive(forAlice()).Return(nil, runner.ErrNotFound).Maybe()
	m.expectApprovals()
	return m
}

// expectApprovals reports the pending list and the stored request events.
func (m *sessionMocks) expectApprovals() {
	m.approvals.EXPECT().ApprovalEvents(forAlice(), m.theRun(), mock.Anything).RunAndReturn(
		func(_ context.Context, _ *model.Run, requests []string) (map[string][]model.SessionEvent, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			out := map[string][]model.SessionEvent{}
			for _, e := range m.rows {
				if e.Kind == string(agent.EventApproval) && slices.Contains(requests, e.Request) {
					out[e.Request] = append(out[e.Request], e)
				}
			}
			return out, nil
		}).Maybe()
	m.approvals.EXPECT().Exchange(m.underLease(), m.theRun(), mock.Anything).RunAndReturn(
		func(ctx context.Context, r *model.Run, q *proto.ApprovalExchange) (proto.ApprovalReply, error) {
			if q.Op == proto.ApprovalSync {
				slot := model.ApprovalSlot{Epoch: r.LeaseEpoch, Session: r.SessionID, Pending: slices.Clone(q.Pending)}
				before, err := lastRuns.Get(ctx, r.TenantID, r.ID)
				if err != nil {
					return proto.ApprovalReply{}, err
				}
				for i := range slot.Pending { // the log keeps what was decided
					for _, rec := range before.ApprovalLog {
						if rec.Handle == slot.Pending[i].Handle {
							slot.Pending[i].Decision, slot.Pending[i].Via = rec.Decision, rec.Via
						}
					}
				}
				if err := lastRuns.Set(ctx, r.TenantID, r.ID, bson.D{{Key: "sessionApprovals", Value: slot}}); err != nil {
					return proto.ApprovalReply{}, err
				}
			}
			fresh, err := lastRuns.Get(ctx, r.TenantID, r.ID)
			if err != nil {
				return proto.ApprovalReply{}, err
			}
			return proto.ApprovalReply{Pending: fresh.PendingApprovals()}, nil
		}).Maybe()
}

// keepAudit is the audit log of the account.
func (m *sessionMocks) keepAudit(ctx context.Context, a *auditmodel.Audit) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.audits = append(m.audits, a)
	m.tenants = append(m.tenants, tenant.MustGet(ctx))
}

func projectRules(t *testing.T, m *sessionMocks, rules []string) (*svcmocks.DefaultStore, *svcmocks.Projects) {
	t.Helper()
	d := svcmocks.NewDefaultStore(t)
	d.EXPECT().ForProject(forAlice(), m.project).Return(&model.RunDefault{TenantID: "alice", ProjectID: m.project, ProjectKey: "DEMO", ApprovalRules: rules}, nil).Maybe()
	p := svcmocks.NewProjects(t)
	p.EXPECT().List(forAlice()).Return([]*projectmodel.Project{{ID: m.project, Key: "DEMO"}}, nil).Maybe()
	return d, p
}
