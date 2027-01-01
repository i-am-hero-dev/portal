package runnercli

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// A beat limit outlasts the time of one try of a report: the report waits for it before
// that time starts, and reaches the hub once.
func TestHubPause_AReportOutlastsItsTryTime(t *testing.T) {
	t.Parallel()
	c, hub, _ := pausedClient(t, nil)
	c.pause.now = utc.Now
	c.pause.close(bucketBeat, "6")
	start := utc.Now()
	_, err := c.Report(t.Context(), "run1", &proto.Report{State: model.RunPreparing})
	require.NoError(t, err)
	assert.GreaterOrEqual(t, utc.Now().Sub(start), 6*time.Second)
	assert.Len(t, hub.sent(), 1)
}

// A wait that would leave the request no time is a refusal, not a request that times out.
func TestHubPause_AWaitLeavesTheRequestItsTime(t *testing.T) {
	c, hub, _ := pausedClient(t, nil)
	c.pause.close(bucketAPI, "3")
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second+500*time.Millisecond)
	defer cancel()
	var out struct{}
	requireRefused(t, c.post(ctx, approvalPath, &proto.ApprovalExchange{Op: proto.ApprovalRules}, &out))
	assert.Empty(t, hub.sent())
}

// What is asked once, in a terminal session or when a lost one is closed, outlasts a limit.
func TestHubPause_WhatIsAskedOnceOutlastsALimit(t *testing.T) {
	t.Parallel()
	run := bson.NewObjectID().Hex()
	approvals, commands := fmt.Sprintf(proto.PathSessionApprovalFmt, run), fmt.Sprintf(proto.PathSessionCommandsFmt, run)
	c, hub, _ := pausedClient(t, map[string]string{approvals: "1", commands: "1"})
	c.pause.now = utc.Now
	door := &judgeDoor{hub: c, run: &proto.Run{ID: run, LeaseEpoch: 1}, session: "session"}
	_, err := door.exchange(proto.WithLeaseEpoch(t.Context(), 1), &proto.ApprovalExchange{Op: proto.ApprovalRules})
	require.NoError(t, err)
	c.closeLostCommands(t.Context(), run, "session", 1, 0, zap.NewNop(), nil)
	c.later.Wait()
	assert.Equal(t, []string{approvals, approvals, commands, commands}, hub.sent())
}

func TestDoctor_ARateLimitedRepoCheckIsAskedAgain(t *testing.T) {
	limited := true
	d := &Doctor{AppAccess: func(context.Context, string) (*proto.RepoAccess, error) {
		if limited {
			return nil, refusal(proto.PathRepoAccess, time.Second)
		}
		return &proto.RepoAccess{App: true}, nil
	}}
	ok, _, verified := d.app(t.Context(), "acme/app")
	assert.False(t, ok)
	assert.False(t, verified)
	limited = false
	ok, _, verified = d.app(t.Context(), "acme/app")
	assert.True(t, ok)
	assert.True(t, verified)
}

// An answer older than its hour is not told as current while the check is refused.
func TestDoctor_AnOldRepoAnswerIsNotVerified(t *testing.T) {
	for was, old := range map[string]appAnswer{"access": {ok: true}, "no access": {why: "not installed"}} {
		old.at = utc.Now().Add(-2 * time.Hour)
		allowed := false
		d := &Doctor{appCache: map[string]appAnswer{"acme/app": old}, AppAccess: func(context.Context, string) (*proto.RepoAccess, error) {
			if !allowed {
				return nil, refusal(proto.PathRepoAccess, time.Second)
			}
			return &proto.RepoAccess{App: !old.ok}, nil
		}}
		for range 2 {
			ok, why, verified := d.app(t.Context(), "acme/app")
			assert.False(t, ok)
			assert.False(t, verified)
			assert.Contains(t, why, "("+was+" 120 min ago)")
		}
		allowed = true
		ok, _, verified := d.app(t.Context(), "acme/app")
		assert.Equal(t, !old.ok, ok, "the next pass asks again")
		assert.True(t, verified)
	}
}
