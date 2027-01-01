package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// dangerPolicy is what the project and its machines say about danger mode.
type dangerPolicy struct {
	on            bool
	err, readyErr error
}

// danger keeps the runs that the mock of the policy was told of.
type danger struct {
	mock           *svcmocks.DangerPolicy
	used           []*model.Run
	askedForRunner *bson.ObjectID
}

func newDanger(t *testing.T, p dangerPolicy) *danger {
	t.Helper()
	d := &danger{mock: svcmocks.NewDangerPolicy(t)}
	e := d.mock.EXPECT()
	e.DangerDefault(mock.Anything, mock.Anything).Return(p.on, p.err).Maybe()
	e.DangerReady(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, pin *bson.ObjectID) error {
		d.askedForRunner = pin
		return p.readyErr
	}).Maybe()
	e.DangerUsed(mock.Anything, mock.Anything).Run(func(_ context.Context, r *model.Run) { d.used = append(d.used, r) }).Return().Maybe()
	return d
}

func TestRuns_Queue_Danger(t *testing.T) {
	token := tenant.Set(context.Background(), "alice")
	person := actor.WithPerson(token, "alice")
	tests := []struct {
		name, mode, pipeline, choice string
		ctx                          context.Context
		policy                       dangerPolicy
		want, overrides              bool
		wantRule, wantErr            string
	}{
		{name: "a project that never set it stays guarded", mode: model.ModeAuto},
		{name: "project default", mode: model.ModeAuto, pipeline: model.SessionPipeline, policy: dangerPolicy{on: true}, want: true, wantRule: "project default"},
		{name: "a schedule or token follows the default the owner set", ctx: token, mode: model.ModeAuto, pipeline: model.SessionPipeline, policy: dangerPolicy{on: true}, want: true, wantRule: "project default"},
		{name: "on for one start", mode: model.ModeAuto, pipeline: model.SessionPipeline, choice: "on", want: true, wantRule: "this run"},
		{name: "off for one start wins over the default", mode: model.ModeAuto, pipeline: model.SessionPipeline, choice: "off", policy: dangerPolicy{on: true}, overrides: true},
		{name: "a standard run is allowed by its sandbox, not by danger mode", mode: model.ModeAuto, policy: dangerPolicy{on: true}},
		{name: "a standard run has nothing to override", mode: model.ModeAuto, choice: "off", policy: dangerPolicy{on: true}},
		{name: "the same when picked for one start", mode: model.ModeAuto, pipeline: "review@v1", choice: "on"},
		{name: "a token cannot turn it on", ctx: token, mode: model.ModeAuto, pipeline: model.SessionPipeline, choice: "on", wantErr: "only a signed-in member"},
		{name: "bare host refused by default", mode: model.ModeHandsOn, policy: dangerPolicy{on: true}, wantErr: "only in a sandbox"},
		{name: "bare host refused by choice", mode: model.ModeHandsOn, choice: "on", wantErr: "only in a sandbox"},
		{name: "bare host with approvals starts", mode: model.ModeHandsOn, choice: "off", policy: dangerPolicy{on: true}, overrides: true},
		{name: "off is no override when the project has it off", mode: model.ModeAuto, pipeline: model.SessionPipeline, choice: "off"},
		{name: "resume and take over: nobody chose", mode: model.ModeHandsOn, choice: "never", policy: dangerPolicy{on: true}},
		{name: "codex has no such mode", mode: model.ModeAuto, pipeline: model.CodexPipeline, choice: "on", wantErr: "not supported for Codex"},
		{name: "a test run has no agent", mode: model.ModeTest, policy: dangerPolicy{on: true}},
		{name: "old machines only", mode: model.ModeAuto, pipeline: model.SessionPipeline, choice: "on", policy: dangerPolicy{readyErr: errors.New("update iamhero")}, wantErr: "update iamhero"},
		{name: "a database error is not a quiet no", mode: model.ModeAuto, policy: dangerPolicy{err: errors.New("mongo is down")}, wantErr: "mongo is down"},
		{name: "unknown value", mode: model.ModeAuto, choice: "yes", wantErr: "unknown danger"},
	}
	for i := range tests {
		tt := &tests[i]
		t.Run(tt.name, func(t *testing.T) {
			s, store, task := queueEnv(t, []taskmodel.TagPair{agentTag}, fixedDefault{})
			s.SetPipelineDefaults(pipelineDefault(t, tt.pipeline, nil))
			danger := newDanger(t, tt.policy)
			s.danger = danger.mock
			ctx := tt.ctx
			if ctx == nil {
				ctx = person
			}
			pin := bson.NewObjectID()
			r, err := s.StartOn(ctx, task.ID.Hex(), tt.mode, &pin, "", model.DangerChoice{Value: tt.choice, IP: "203.0.113.7", Device: "Safari on iOS"})
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				require.Empty(t, store.created, "refused, not started with approvals")
				require.Empty(t, danger.used)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, r.Danger)
			require.Len(t, danger.used, map[bool]int{true: 1}[tt.want || tt.overrides], "a danger start and an override are audited")
			require.Equal(t, tt.overrides, r.DangerChoice.Overrides)
			if !tt.want {
				require.Empty(t, r.ApprovalLog)
				return
			}
			require.Equal(t, &pin, danger.askedForRunner)
			require.Len(t, r.ApprovalLog, 1, "one line for the whole run")
			rec := r.ApprovalLog[0]
			require.Equal(t, []string{model.ApprovedByDanger, tt.wantRule, "203.0.113.7", "Safari on iOS"}, []string{rec.Via, rec.Rule, rec.IP, rec.Device})
			require.Equal(t, actor.Person(ctx), rec.ActorID)
		})
	}
}

func TestRunDefaults_DangerReady(t *testing.T) {
	old, fresh := &model.Runner{ID: bson.NewObjectID()}, &model.Runner{ID: bson.NewObjectID(), Status: model.Status{Danger: true}}
	d := NewRunDefaults(nil, nil, nil, ownRunners(t, nil, old, fresh))
	require.NoError(t, d.DangerReady(t.Context(), nil))
	require.NoError(t, d.DangerReady(t.Context(), &fresh.ID))
	require.ErrorContains(t, d.DangerReady(t.Context(), &old.ID), "update iamhero")
	d = NewRunDefaults(nil, nil, nil, ownRunners(t, nil, old))
	require.ErrorContains(t, d.DangerReady(t.Context(), nil), "update iamhero")
}

func TestDangerAnswers(t *testing.T) {
	q := &proto.ApprovalExchange{Op: proto.ApprovalSync, Pending: []model.SessionApproval{{Handle: "a", Tool: "Bash"}, {Handle: "b", Tool: model.QuestionTool}}}
	got := dangerAnswers(q).Pending
	require.Equal(t, []string{model.Allow, model.Deny}, []string{got[0].Decision, got[1].Decision})
	require.Empty(t, q.Pending[0].Decision, "the request itself is not changed")
	require.Empty(t, dangerAnswers(&proto.ApprovalExchange{Op: proto.ApprovalRules}).Rules)
}
