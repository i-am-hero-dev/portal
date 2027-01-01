//go:build night

package runnercli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// The hub applied the loss of the agent, but every answer to it was lost. A person
// retries the session, and only then the runner sends the same loss once more. The
// session does not become lost again.
func TestKeeperIssue_ARetryBetweenTheTriesStays(t *testing.T) {
	t.Parallel()
	var e *sendEnv
	tries := 0
	retried := make(chan error, 1)
	e = startSendEnv(t, listeningAgent, true, func(s *sendEnv) {
		s.beat = time.Hour // the reports of this test only
		s.reported = func(sent *proto.Report, _ string) bool {
			if sent.KeeperIssue == "" {
				return false
			}
			tries++
			if tries == 3 { // the last one of the first round
				retried <- s.retryStored()
			}
			return tries <= 3
		}
	})
	e.stop()
	ctx := proto.WithLeaseEpoch(t.Context(), e.run.LeaseEpoch)
	c := NewClient(e.hub, "paired")
	_, err := c.Readopt(ctx, e.run.ID.Hex(), e.run.LeaseEpoch) // it learns that the hub knows numbers
	require.NoError(t, err)

	require.NoError(t, c.keeperIssueAfter(ctx, e.cfg.DataDir, e.run.ID.Hex(), e.fresh().SessionID, model.KeeperLost, 10*time.Millisecond))
	require.NoError(t, <-retried)
	assert.Equal(t, 4, tries)
	assert.Empty(t, e.fresh().KeeperIssue)
	assert.Equal(t, 1, e.fresh().KeeperRetries)
}

// The hub applied the loss and then answered 500. Before the next try a person
// retries the session, and another process of the runner takes it over: the hub
// knows a higher number by then. The session does not become lost again.
func TestKeeperIssue_ARetryAfterAnError500Stays(t *testing.T) {
	t.Parallel()
	e := startSendEnv(t, listeningAgent, true, func(s *sendEnv) { s.beat = time.Hour })
	e.stop()
	ctx, run := proto.WithLeaseEpoch(t.Context(), e.run.LeaseEpoch), e.run.ID.Hex()
	to, err := url.Parse(e.hub)
	require.NoError(t, err)
	var numbers []int64
	proxy := httputil.NewSingleHostReverseProxy(to)
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, readErr := io.ReadAll(r.Body)
		assert.NoError(t, readErr)
		r.Body = io.NopCloser(bytes.NewReader(body))
		var sent proto.Report
		assert.NoError(t, json.Unmarshal(body, &sent))
		if sent.KeeperIssue != "" {
			numbers = append(numbers, sent.Number)
		}
		if sent.KeeperIssue == "" || len(numbers) > 1 {
			proxy.ServeHTTP(w, r)
			return
		}
		proxy.ServeHTTP(httptest.NewRecorder(), r)
		assert.Equal(t, model.KeeperLost, e.fresh().KeeperIssue)
		assert.NoError(t, e.retryStored())
		_, takeErr := NewClient(e.hub, "paired").Readopt(ctx, run, e.run.LeaseEpoch)
		assert.NoError(t, takeErr)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(front.Close)
	c := NewClient(front.URL, "paired")
	_, err = c.Readopt(ctx, run, e.run.LeaseEpoch)
	require.NoError(t, err)
	require.NoError(t, c.keeperIssueAfter(ctx, e.cfg.DataDir, run, e.fresh().SessionID, model.KeeperLost, 10*time.Millisecond))
	require.Len(t, numbers, 2)
	assert.Equal(t, numbers[0], numbers[1])
	assert.Greater(t, e.fresh().LastReport, numbers[1])
	assert.Empty(t, e.fresh().KeeperIssue)
	assert.Equal(t, 1, e.fresh().KeeperRetries)
}

// retryStored carries out a Retry on the hub's side: a person asks for it, and the
// runner says that it has the agent again.
func (e *sendEnv) retryStored() error {
	ctx := proto.WithLeaseEpoch(e.t.Context(), e.run.LeaseEpoch)
	for _, q := range []*proto.CommandRequest{
		{Op: proto.CommandClose}, // as the runner does when the agent is lost
		{Op: proto.CommandEnqueue, ID: "retry-1", Kind: proto.CommandRetry, Expires: utc.Now().Add(time.Minute)},
		{Op: proto.CommandNext},
		{Op: proto.CommandResume, ID: "retry-1", Keeper: "second"},
	} {
		if _, err := e.cmds.Store.Commands(ctx, e.fresh(), q); err != nil {
			return err
		}
	}
	return nil
}
