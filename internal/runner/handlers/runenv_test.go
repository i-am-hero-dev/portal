package handlers_test

import (
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/handlers"
	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/service"
)

func runEnv(t *testing.T) (*env, *taskBook) {
	t.Helper()
	return runEnvWith(t, nil, nil)
}

// runEnvWith also enables branch delivery with app and links.
func runEnvWith(t *testing.T, app service.AppGitHub, links service.TaskLinks) (*env, *taskBook) {
	t.Helper()
	return runEnvOn(t, newRunStore(t), app, links, runSetup)
}

// runEnvOn serves the handler with the run service over runs; setup runs on the
// handler before its routes are registered.
func runEnvOn(t *testing.T, runs runner.RunStorage, app service.AppGitHub, links service.TaskLinks, setup []func(*handlers.Handler)) (*env, *taskBook) {
	t.Helper()
	tasks := newTaskBook(t)
	rs, err := service.NewRuns(service.RunConfig{Runs: runs, Tasks: tasks.store, Available: everyTaskAvailable(t), Workflows: quietWorkflows(t), Log: zap.NewNop()})
	require.NoError(t, err)
	rs.SetPollEvery(10 * time.Millisecond)
	if app != nil {
		rs.SetDelivery(app, links)
	}
	lastRuns, lastTokens, lastStatus, lastService, lastTasks = runs, newTokenLog(t), newStatusLog(t), rs, tasks
	rs.SetTokens(lastTokens.ports)
	rs.SetAgentRuns(aliceEndpoint(t), lastStatus.store)
	setups := append([]func(*handlers.Handler){func(h *handlers.Handler) { h.SetRuns(rs); h.SetLeaseWait(50 * time.Millisecond) }}, setup...)
	e := newEnv(t, setups...)
	rs.SetRunnerCheck(e.store)
	return e, tasks
}

// lastRuns / lastTokens: the storage and token fake of the newest runEnv
// (tests insert auto runs directly; there is no auto button yet).
var (
	lastRuns   runner.RunStorage
	lastTokens *tokenLog
	lastStatus *statusLog
	lastTasks  *taskBook
	// lastService is the run service, for tests that add options.
	lastService *service.Runs
	// runSetup runs on the handler before its routes are registered (tests
	// that enable more parts).
	runSetup []func(*handlers.Handler)
	// accessLog runs before the routes, as the hub's access log does.
	accessLog fiber.Handler
)

// noCodexWork: no Codex session ran on any task.
func noCodexWork(t *testing.T) *mocks.CodexWorked {
	t.Helper()
	m := mocks.NewCodexWorked(t)
	m.EXPECT().CodexWorked(anything, anything).Return(nil, nil).Maybe()
	return m
}
