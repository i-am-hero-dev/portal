package refresh

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/mocks"
	"go.uber.org/zap"
)

// The request is over before Temporal answers, and its end does not stop the start.
func TestStarter_LaterDoesNotHoldTheRequest(t *testing.T) {
	answer, done := make(chan struct{}), make(chan error, 1)
	tc := &mocks.Client{}
	tc.On("SignalWithStartWorkflow", mock.Anything, WorkflowID("acme/app"), againSignal, nil, mock.Anything, WorkflowName, "acme/app").
		Run(func(args mock.Arguments) {
			<-answer
			done <- args.Get(0).(context.Context).Err()
		}).Return(nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	NewStarter(tc, "q").Later(zap.NewNop())(ctx, "acme/app")
	cancel()
	close(answer)
	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-time.After(5 * time.Second):
		require.Fail(t, "never started")
	}
}
