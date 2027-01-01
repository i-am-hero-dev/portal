package runnercli

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

// A heartbeat on its way when the preparation ends comes before the next state.
func TestBeatPreparing_StopWaitsForAHeartbeatOnItsWay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		arrived := false
		report := func(string, *int) (*proto.ReportReply, error) {
			time.Sleep(3 * time.Second)
			arrived = true
			return &proto.ReportReply{}, nil
		}
		_, stop := (&Loop{Beat: time.Second}).beatPreparing(context.Background(), report, zap.NewNop())
		time.Sleep(2 * time.Second)
		stop()
		assert.True(t, arrived)
		stop() // a second call returns at once
	})
}
