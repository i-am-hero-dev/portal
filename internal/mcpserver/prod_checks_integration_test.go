//go:build integration

package mcpserver_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	tasksvc "iamhero.dev/internal/task/service"
)

// fakeStarter stands in for the Temporal workflow (HERO-145).
type fakeStarter struct {
	mu    sync.Mutex
	waits []bool
}

func (f *fakeStarter) Start(_ context.Context, _, _ string, wait bool) (passed, failed int, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.waits = append(f.waits, wait)
	return 1, 0, nil
}

func (f *fakeStarter) calls() []bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]bool(nil), f.waits...)
}

func TestProdChecks_OnDemandAndOnReview(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	f := setup(t)
	fs := &fakeStarter{}
	svc, ok := f.tasks.(*tasksvc.TaskService)
	require.True(t, ok)
	svc.SetProdChecks(fs)

	text, isErr := f.call(t, "create_task", map[string]any{
		"project_key": f.workProjectKey, "title": "prod checks",
		"scenarios": []string{"@prod\nScenario: up\nThen GET https://iamhero.dev/healthz\nexpect status 200"},
	})
	require.False(t, isErr, text)
	var out struct {
		Task struct {
			Key string `json:"key"`
		} `json:"task"`
	}
	require.NoError(t, json.Unmarshal([]byte(text), &out))

	text, isErr = f.call(t, "run_prod_checks", map[string]any{keyArg: out.Task.Key})
	require.False(t, isErr, text)
	assert.Contains(t, text, `"passed":1`)
	require.Equal(t, []bool{true}, fs.calls(), "on demand waits for the result")

	_, isErr = f.call(t, "update_task", map[string]any{keyArg: out.Task.Key, "status": "in_progress"})
	require.False(t, isErr)
	text, isErr = f.call(t, "update_task", map[string]any{keyArg: out.Task.Key, "status": "review"})
	require.False(t, isErr, text)
	require.Equal(t, []bool{true, false}, fs.calls(), "the move to review starts them without waiting")

	text, isErr = f.call(t, "run_prod_checks", map[string]any{keyArg: f.workKey})
	require.True(t, isErr)
	assert.Contains(t, text, "no @prod scenario")
}
