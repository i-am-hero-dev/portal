//go:build integration

package handlers_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

const helloTestOnly = `{"version":"v1","maxRuns":1,"minFreeGB":5,"freeGB":50,"modes":["test"]}`

func TestLease_OnlyModesTheRunnerCanDo(t *testing.T) {
	e, tasks := runEnv(t)
	linux, mac := e.pairAs(t, "alice"), e.pairAs(t, "alice")
	e.do(t, jsonReq("/api/runner/v1/hello", helloTestOnly, linux))
	e.do(t, jsonReq("/api/runner/v1/hello", helloOK, mac)) // no modes: an older runner, takes anything
	task := tasks.add("HERO-1")
	queueAuto(t, task)

	code, _ := e.lease(t, linux)
	require.Equal(t, http.StatusNoContent, code, "a test-only machine gets no agent run")
	_, run := e.lease(t, mac)
	require.Equal(t, "auto", run.Mode)
}
