package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	workermocks "iamhero.dev/pkg/temporaltest/mocks"
)

// stoppedWorker starts, and has to be stopped again.
func stoppedWorker(t *testing.T) *workermocks.Worker {
	w := workermocks.NewWorker(t)
	w.EXPECT().Start().Return(nil).Once()
	w.EXPECT().Stop().Once()
	return w
}

func TestReadyLine(t *testing.T) {
	assert.Equal(t, "0123abcd 42\n", readyLine("acme/demo@0123abcd", 42))
	assert.Equal(t, " 42\n", readyLine("", 42), "a build that does not know its commit never passes")
}

func TestServe_SaysReadyOnlyAfterTheStart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "ready")
	failing := workermocks.NewWorker(t)
	failing.EXPECT().Start().Return(errors.New("no namespace")).Once()
	err := serve(failing, nil, nil, file)
	require.ErrorContains(t, err, "no namespace")
	assert.NoFileExists(t, file)

	w := stoppedWorker(t)
	stop := make(chan any)
	done := make(chan error, 1)
	go func() { done <- serve(w, nil, stop, file) }()
	require.Eventually(t, func() bool {
		raw, readErr := os.ReadFile(file)
		return readErr == nil && len(raw) > 0
	}, 5*time.Second, 10*time.Millisecond)
	close(stop)
	require.NoError(t, <-done)
}

func TestServe_EndsWhenTheWorkerFails(t *testing.T) {
	report, fatal := onFatal(zap.NewNop())
	report(errors.New("first"))
	report(errors.New("second"))
	w := stoppedWorker(t)
	require.ErrorContains(t, serve(w, fatal, nil, ""), "first")
}
