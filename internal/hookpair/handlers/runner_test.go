package handlers_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/hookpair/proto"
	rmodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/tenant"
)

// runnerMinter stands in for the runner service.
type runnerMinter struct {
	err     error
	names   []string
	tenants []string
}

func (m *runnerMinter) MintRunner(ctx context.Context, name, host string) (string, *rmodel.Runner, error) {
	if m.err != nil {
		return "", nil, m.err
	}
	m.names = append(m.names, name+"@"+host)
	m.tenants = append(m.tenants, tenant.MustGet(ctx))
	return "rnr_testtoken", &rmodel.Runner{ID: bson.NewObjectID(), Name: name}, nil
}

func (e *env) startWithRunner(t *testing.T) proto.StartResponse {
	t.Helper()
	status, body := e.do(t, post(proto.PathStart, `{"name":"hook @ MacBook","host":"MacBook.local","runnerName":"macbook"}`))
	require.Equal(t, http.StatusCreated, status, body)
	var out proto.StartResponse
	require.NoError(t, jsonUnmarshal(body, &out))
	return out
}

func (e *env) approve(t *testing.T, code string) {
	t.Helper()
	status, body := e.do(t, owner(http.MethodPost, "/settings/hook-login/decide", url.Values{"code": {code}, "approve": {"true"}}))
	require.Equal(t, http.StatusOK, status, body)
}

// One login asks for a runner too: the owner sees it on the approval card,
// and the single approval hands out both tokens, for the approving tenant.
func TestLogin_OneApprovalAlsoPairsTheRunner(t *testing.T) {
	e := newEnv(t)
	rm := &runnerMinter{}
	e.svc.SetRunners(rm)
	p := e.startWithRunner(t)

	_, body := e.do(t, owner(http.MethodGet, "/settings/hook-login/code?code="+url.QueryEscape(p.Code), nil))
	assert.Contains(t, body, "Approve also registers this computer as runner")
	assert.Contains(t, body, "macbook")

	e.approve(t, p.Code)
	status, got := e.poll(t, p.Secret)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, "ihr_testtoken", got.Token)
	assert.Equal(t, "rnr_testtoken", got.RunnerToken)
	assert.Equal(t, "macbook", got.RunnerName)
	assert.NotEmpty(t, got.RunnerID)
	assert.Empty(t, got.RunnerError)
	assert.Equal(t, []string{"macbook@MacBook.local"}, rm.names)
	assert.Equal(t, []string{"owner"}, rm.tenants)
}

// A plan without room for another runner still gives the hook token and
// says why there is no runner; a plain login asks for no runner at all.
func TestLogin_RunnerRefusedKeepsTheHookToken(t *testing.T) {
	e := newEnv(t)
	rm := &runnerMinter{err: errors.New("your plan allows 1 runner")}
	e.svc.SetRunners(rm)
	p := e.startWithRunner(t)
	e.approve(t, p.Code)
	_, got := e.poll(t, p.Secret)
	assert.Equal(t, "ihr_testtoken", got.Token)
	assert.Empty(t, got.RunnerToken)
	assert.Equal(t, "your plan allows 1 runner", got.RunnerError)

	rm.err = nil
	plain := e.start(t)
	e.approve(t, plain.Code)
	_, got = e.poll(t, plain.Secret)
	assert.Empty(t, got.RunnerToken)
	assert.Empty(t, got.RunnerError)
	assert.Empty(t, rm.names, "no runner unless the machine asked")
}

func jsonUnmarshal(body string, out any) error { return json.Unmarshal([]byte(body), out) }
