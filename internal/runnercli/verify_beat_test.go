package runnercli

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

// The owner's Stop reaches a run that is in verify: the heartbeat goes on
// during verify and a cancel ends it (HERO-285 review).
func TestBeatDuring_StopEndsVerify(t *testing.T) {
	beats := 0
	a := &autoRun{
		l: &Loop{Beat: 10 * time.Millisecond}, log: zap.NewNop(),
		report: func(string, *int) (*proto.ReportReply, error) {
			beats++
			return &proto.ReportReply{Cancel: beats >= 2}, nil
		},
	}
	_, err := a.beatDuring(context.Background(), func(ctx context.Context) (VerifyResult, error) {
		<-ctx.Done() // a long verify, cut by the Stop
		return VerifyResult{}, ctx.Err()
	})
	require.ErrorIs(t, err, errRunStopped)
	assert.GreaterOrEqual(t, beats, 2)

	a.report = func(string, *int) (*proto.ReportReply, error) { return &proto.ReportReply{}, nil }
	res, err := a.beatDuring(context.Background(), func(context.Context) (VerifyResult, error) {
		time.Sleep(30 * time.Millisecond)
		return VerifyResult{Pass: true}, nil
	})
	require.NoError(t, err)
	assert.True(t, res.Pass)
}
