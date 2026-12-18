package runnercli

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// killedOnce kills the first browser run (137) and lets the next one pass.
type killedOnce struct {
	fakeDocker
	kills int
}

func (k *killedOnce) run(ctx context.Context, args ...string) (out string, code int, err error) {
	if len(args) > 0 && args[0] == "inspect" {
		k.mu.Lock()
		k.calls = append(k.calls, strings.Join(args, " "))
		k.mu.Unlock()
		return "true\n", 0, nil
	}
	if len(args) > 0 && args[0] == "run" && containsString(args, BrowserImage) && k.kills > 0 {
		k.kills--
		return "", killedCode, nil
	}
	return k.fakeDocker.run(ctx, args...)
}

// A browser killed once (out of memory) is run again and the run goes on.
func TestBrowserCheck_KilledBrowserRetriedOnce(t *testing.T) {
	k := &killedOnce{fakeDocker: fakeDocker{code: 0, result: `{"pass":true,"views":[]}`}, kills: 1}
	var said strings.Builder
	v := &verifier{CacheDir: t.TempDir(), docker: k.run, Out: func(s string) { said.WriteString(s) }}
	found, err := v.browserCheck(context.Background(), startPlan(t))
	require.NoError(t, err)
	assert.Empty(t, found)
	assert.Contains(t, said.String(), "out of memory: true")
	all := strings.Join(k.calls, "\n")
	assert.Contains(t, all, "inspect -f {{.State.OOMKilled}} iamhero-check-")
	assert.NotContains(t, all, "run --rm --name", "kept to read OOMKilled")
}

// Killed twice is still the runner's error, not a finding for the agent.
func TestBrowserCheck_KilledTwiceIsTheRunners(t *testing.T) {
	k := &killedOnce{fakeDocker: fakeDocker{code: 0}, kills: 2}
	v := &verifier{CacheDir: t.TempDir(), docker: k.run}
	_, err := v.browserCheck(context.Background(), startPlan(t))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "exit 137")
}
