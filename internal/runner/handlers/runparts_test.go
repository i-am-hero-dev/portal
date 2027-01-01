package handlers_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/apitoken"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// aliceEndpoint gives every project of alice the same model endpoint.
func aliceEndpoint(t *testing.T) *svcmocks.EndpointResolver {
	t.Helper()
	m := svcmocks.NewEndpointResolver(t)
	m.EXPECT().Resolve(anything, "alice", anything, anything).Return("https://gateway.example.com", "ck-secret", true, nil).Maybe()
	return m
}

// statusLog keeps the status changes as "id status".
type statusLog struct {
	store *svcmocks.TaskStatus
	mu    sync.Mutex
	moved []string
}

func newStatusLog(t *testing.T) *statusLog {
	t.Helper()
	l := &statusLog{store: svcmocks.NewTaskStatus(t)}
	l.store.EXPECT().Update(anything, anything, anything).
		RunAndReturn(func(_ context.Context, id string, in *task.UpdateInput) (*taskmodel.Task, error) {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.moved = append(l.moved, id+" "+*in.Status)
			return nil, nil
		}).Maybe()
	return l
}

// tokenLog keeps what was minted and revoked. The run service also asks its
// tokens for their ids, so ports joins the two mocks.
type tokenLog struct {
	ports   tokenPorts
	mu      sync.Mutex
	minted  []string
	revoked []string
	judges  []string // the review keys of the last one
	answers string   // the review id of the last one
}

type tokenPorts struct {
	*svcmocks.RunTokens
	*svcmocks.RunTokenLister
}

func newTokenLog(t *testing.T) *tokenLog {
	t.Helper()
	l := &tokenLog{ports: tokenPorts{svcmocks.NewRunTokens(t), svcmocks.NewRunTokenLister(t)}}
	of := func(tenantID string) any {
		return mock.MatchedBy(func(in *apitoken.RunTokenInput) bool { return in.TenantID == tenantID })
	}
	e := l.ports.RunTokens.EXPECT()
	e.MintRun(anything, of("alice")).RunAndReturn(func(_ context.Context, in *apitoken.RunTokenInput) (string, time.Time, error) {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.judges, l.answers = in.ReviewKeys, in.ReviewID
		l.minted = append(l.minted, in.RunID+" "+in.TaskKey)
		return "ihr_run_" + in.RunID, utc.Now().Add(apitoken.RunTokenTTL), nil
	}).Maybe()
	e.MintOrchestrator(anything, anything).
		RunAndReturn(func(_ context.Context, in *apitoken.OrchestratorTokenInput) (string, time.Time, error) {
			return "", time.Time{}, errors.New("not in these tests: " + in.RunID)
		}).Maybe()
	e.RevokeRun(anything, "alice", anything).RunAndReturn(func(_ context.Context, _, runID string) error {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.revoked = append(l.revoked, runID)
		return nil
	}).Maybe()
	l.ports.RunTokenLister.EXPECT().RunTokenIDs(anything, "alice", anything).
		RunAndReturn(func(_ context.Context, _, runID string) ([]string, error) {
			return []string{"token-of-" + runID}, nil
		}).Maybe()
	return l
}
