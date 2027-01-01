package service_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Our line in front of the text does not count: a full-length question and
// answer pass between sessions with long ids on a machine with a long name.
func TestDM_FullLengthAnswerIsForwarded(t *testing.T) {
	polled := utc.Now().Add(-5 * time.Second)
	a, b, machine := "codex-"+strings.Repeat("a", 36), "codex-"+strings.Repeat("b", 36), strings.Repeat("m", 64)
	store := &dmStore{}
	svc, err := service.New(service.Config{
		Storage: store, Tasks: fbTasks{}, Logger: zap.NewNop(), Clock: utc.Now,
		Sessions: fbSessions{
			a: {SessionID: a, Machine: machine, ChannelSeenAt: &polled},
			b: {SessionID: b, Machine: machine, ChannelSeenAt: &polled},
		},
	})
	require.NoError(t, err)
	ctx, full := tenant.Set(context.Background(), "u1"), strings.Repeat("ї", agentmsg.MaxDirectText)
	m, err := svc.SendFromSession(ctx, b, a, full)
	require.NoError(t, err)
	_, err = svc.ReplyAndForward(ctx, b, full, m.ID.Hex())
	require.NoError(t, err)
	back := store.forwardsTo(a)
	require.Len(t, back, 1)
	assert.True(t, strings.HasSuffix(back[0].Text, "]\n"+full))

	_, err = svc.SendFromSession(ctx, b, a, full+"ї")
	require.Error(t, err)
}
