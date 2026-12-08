//go:build integration

package handlers_test

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

type fakeEndpoint struct{}

func (fakeEndpoint) Resolve(context.Context, string, bson.ObjectID) (base, key string, ok bool, err error) {
	return "https://cerber.example.com", "ck-secret", true, nil
}

type fakeStatus struct {
	mu    sync.Mutex
	moved []string
}

func (f *fakeStatus) Update(_ context.Context, id string, in *task.UpdateInput) (*taskmodel.Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.moved = append(f.moved, id+" "+*in.Status)
	return nil, nil
}

func TestAutoRun_EndpointOnLeaseAndHandoverOnce(t *testing.T) {
	e, tasks := runEnv(t)
	tokA, tokB := e.pairAs(t, "alice"), e.pairAs(t, "bob")
	tk := tasks.add("HERO-1")

	code, body := e.do(t, formReq(http.MethodPost, "/tasks/"+tk.ID.Hex()+"/runs/auto", nil, "alice"))
	require.Equal(t, http.StatusOK, code, body)
	require.Contains(t, body, "auto")
	_, run := e.lease(t, tokA)
	require.Equal(t, "auto", run.Mode)
	require.Equal(t, "https://cerber.example.com", run.EndpointBase)
	require.Equal(t, "ck-secret", run.EndpointKey)
	require.NotEmpty(t, run.MCPToken)

	path := fmt.Sprintf(proto.PathHandoverFmt, run.ID)
	code, _ = e.do(t, jsonReq(path, `{}`, tokB))
	require.Equal(t, http.StatusNotFound, code, "another runner cannot hand it over")
	for range 2 {
		code, _ = e.do(t, jsonReq(path, `{}`, tokA))
		require.Equal(t, http.StatusNoContent, code)
	}
	require.Equal(t, []string{tk.ID.Hex() + " review"}, lastStatus.moved, "moved to review once")
}

func TestTestRun_GetsNoEndpointAndNoHandover(t *testing.T) {
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	e.startTest(t, tasks.add("HERO-1"))
	_, run := e.lease(t, tok)
	require.Empty(t, run.EndpointKey)
	code, _ := e.do(t, jsonReq(fmt.Sprintf(proto.PathHandoverFmt, run.ID), `{}`, tok))
	require.Equal(t, http.StatusNotFound, code)
}
