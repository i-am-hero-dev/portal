package holdtimer

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/testsuite"

	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
)

type busyBus struct {
	event.Publisher
	fails int
	got   []*eventmodel.Event
}

func (b *busyBus) Publish(_ context.Context, evt *eventmodel.Event) error {
	if b.fails > 0 {
		b.fails--
		return errors.New("bus down")
	}
	b.got = append(b.got, evt)
	return nil
}

// The date comes once: a bus that is down for a moment must not swallow it.
func TestWorkflow_AnnouncesTheTaskOnce(t *testing.T) {
	bus := &busyBus{fails: 2}
	env := new(testsuite.WorkflowTestSuite).NewTestWorkflowEnvironment()
	Register(env, bus)
	env.ExecuteWorkflow(workflowName, Input{TenantID: "acme", TaskID: "64b000000000000000000001"})
	require.NoError(t, env.GetWorkflowError())
	require.Len(t, bus.got, 1)
	assert.Equal(t, Topic, bus.got[0].EventType)
	assert.Equal(t, "acme", bus.got[0].TenantID)
	assert.JSONEq(t, `{"taskID":"64b000000000000000000001"}`, string(bus.got[0].Data))
}
