package logincli_test

import (
	"bytes"
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/hookpair/proto"
	"iamhero.dev/internal/logincli"
)

// A machine that is not a runner yet stores the runner the hub created with
// the same approval; the runner token is handed to SaveRunner, never printed.
func TestLogin_SavesTheRunnerFromTheSameApproval(t *testing.T) {
	srv := hub(t, proto.PollResponse{State: proto.StateApproved, Token: "ihr_hook", RunnerToken: "rnr_secret", RunnerID: "r1", RunnerName: "mybox"}, http.StatusCreated)
	o := opts(srv, t.TempDir())
	var saved []string
	o.RunnerName = "mybox"
	o.SaveRunner = func(hub, id, name, token string) error {
		saved = append(saved, hub+"|"+id+"|"+name+"|"+token)
		return nil
	}
	var out bytes.Buffer
	require.NoError(t, logincli.Login(context.Background(), &out, o))
	assert.Equal(t, []string{srv.URL + "|r1|mybox|rnr_secret"}, saved)
	assert.NotContains(t, out.String(), "rnr_secret")
}

// The hub refusing the runner (plan cap) is said, and the login still
// succeeds with the hook token.
func TestLogin_RunnerRefusedIsSaid(t *testing.T) {
	srv := hub(t, proto.PollResponse{State: proto.StateApproved, Token: "ihr_hook", RunnerError: "your plan allows 1 runner"}, http.StatusCreated)
	o := opts(srv, t.TempDir())
	o.RunnerName = "mybox"
	o.SaveRunner = func(_, _, _, _ string) error { t.Fatal("no runner to save"); return nil }
	var out bytes.Buffer
	require.NoError(t, logincli.Login(context.Background(), &out, o))
	assert.Contains(t, out.String(), "Not paired as a runner: your plan allows 1 runner")
}
