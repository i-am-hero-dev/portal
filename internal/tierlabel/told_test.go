package tierlabel_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"
	temporalmocks "go.temporal.io/sdk/mocks"
	"go.uber.org/zap"

	"iamhero.dev/internal/tierlabel"
	"iamhero.dev/pkg/tenant"
)

// The page that sets a tier does not wait for Temporal.
func TestStarter_ToldDoesNotWaitForTemporal(t *testing.T) {
	tc, release, asked := temporalmocks.NewClient(t), make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(release) })
	tc.On("SignalWithStartWorkflow", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Run(func(mock.Arguments) {
			close(asked)
			<-release
		}).Return(temporalmocks.NewWorkflowRun(t), nil)
	told := (&tierlabel.Starter{TC: tc, Queue: "q"}).Told(zap.NewNop())
	done := make(chan struct{})
	go func() {
		told(tenant.Set(context.Background(), "alice"), bson.NewObjectID())
		close(done)
	}()
	for _, c := range []chan struct{}{done, asked} {
		select {
		case <-c:
		case <-time.After(3 * time.Second):
			t.Fatal("the writer waited for Temporal, or nothing was asked")
		}
	}
}
