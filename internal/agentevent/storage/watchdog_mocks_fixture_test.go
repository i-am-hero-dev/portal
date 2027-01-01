//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"

	servicemocks "iamhero.dev/internal/agentevent/service/mocks"
	pushservice "iamhero.dev/internal/push/service"
)

// fixedThresholds gives every project a silence limit of a minute.
func fixedThresholds(t *testing.T) *servicemocks.Thresholds {
	t.Helper()
	m := servicemocks.NewThresholds(t)
	limit := func(string, string) time.Duration { return time.Minute }
	m.EXPECT().Snapshot(mock.Anything).Return(limit, nil).Maybe()
	return m
}

func oneOwner(t *testing.T) *servicemocks.Owners {
	t.Helper()
	m := servicemocks.NewOwners(t)
	m.EXPECT().OwnerOf(mock.Anything, mock.Anything).Return("owner-1", nil).Maybe()
	return m
}

// pushes captures what the pusher mock was asked to send; devices is how many take a push.
type pushes struct {
	devices, calls int
	to             string
	sent           []pushservice.Payload
}

func (p *pushes) mock(t *testing.T) *servicemocks.Pusher {
	t.Helper()
	m := servicemocks.NewPusher(t)
	m.EXPECT().Enabled().Return(true).Maybe()
	m.EXPECT().DeliverToUser(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, user string, pl pushservice.Payload) (pushservice.Result, error) {
			p.calls++
			p.to = user
			if p.devices > 0 {
				p.sent = append(p.sent, pl)
			}
			return pushservice.Result{Sent: p.devices}, nil
		}).Maybe()
	return m
}
