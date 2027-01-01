package runnercli

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runnercli/mocks"
)

// deliverHub is what a Deliverer mock records; token "" means the App has no access.
type deliverHub struct {
	token     string
	opened    []*proto.OpenPRRequest
	delivered []*proto.Delivery
}

func (h *deliverHub) mock(t *testing.T) *mocks.Deliverer {
	t.Helper()
	m := mocks.NewDeliverer(t)
	m.EXPECT().PushToken(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(h.pushToken).Maybe()
	m.EXPECT().OpenPR(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(h.openPR).Maybe()
	m.EXPECT().Deliver(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(h.deliver).Maybe()
	m.EXPECT().Handover(mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
	m.EXPECT().AttachFile(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
	return m
}

func (h *deliverHub) pushToken(context.Context, string, string) (string, error) {
	if h.token == "" {
		return "", errors.New("the iamhero GitHub App has no access to this repo")
	}
	return h.token, nil
}

func (h *deliverHub) openPR(_ context.Context, _ string, req *proto.OpenPRRequest) (*proto.Delivery, error) {
	h.opened = append(h.opened, req)
	return &proto.Delivery{Repo: req.Repo, Branch: req.Head, By: "app:iamhero", PRURL: "https://github.com/" + req.Repo + "/pull/7", PRNumber: 7}, nil
}

func (h *deliverHub) deliver(_ context.Context, _ string, d *proto.Delivery) error {
	h.delivered = append(h.delivered, d)
	return nil
}

func TestDeliver_NothingWithoutNewCommits(t *testing.T) {
	t.Parallel()
	checkout := gitRepo(t)
	run(t, checkout, "update-ref", "refs/remotes/origin/main", "HEAD")
	ws := newWorkspace(t, checkout)
	f, err := ws.Prepare(context.Background(), "r1", "HERO-1", []string{"alice/portal"})
	require.NoError(t, err)
	hub := &deliverHub{}
	stuck, errs := ws.deliver(context.Background(), hub.mock(t), "r1", "", f, DeliverPR)
	require.Empty(t, errs)
	require.Zero(t, stuck)
	require.Empty(t, hub.delivered)
}

func TestGitConfigEnv(t *testing.T) {
	require.Equal(t, []string{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=a.b", "GIT_CONFIG_VALUE_0=v"}, gitConfigEnv("a.b", "v"))
}
