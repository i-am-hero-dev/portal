package service_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/push/service"
	"iamhero.dev/pkg/tenant"
)

// A person's devices are found in every tenant they registered in, and only
// theirs: a member of the same shared workspace who enabled push elsewhere is
// not reached. A device the push service reports gone is forgotten within the
// tenant it was registered in, though the call carries another tenant.
func TestService_NotifyUser_ReachesThePersonAcrossTenants(t *testing.T) {
	svc, store, fake := newSvc(t, true)
	_, err := svc.Subscribe(tenant.Set(context.Background(), "alice"), "alice", in("https://push.example/alice-phone"))
	require.NoError(t, err)
	_, err = svc.Subscribe(tenant.Set(context.Background(), "shared"), "alice", in("https://push.example/alice-laptop"))
	require.NoError(t, err)
	_, err = svc.Subscribe(tenant.Set(context.Background(), "shared"), "bob", in("https://push.example/bob"))
	require.NoError(t, err)
	fake.Status["https://push.example/alice-laptop"] = 410

	require.NoError(t, svc.NotifyUser(tenant.Set(context.Background(), "shared"), "alice", service.Payload{Title: "T", Body: "B", URL: "/t/HERO-1", Tag: "x"}))

	assert.Len(t, fake.Sent["https://push.example/alice-phone"], 1)
	assert.Len(t, fake.Sent["https://push.example/alice-laptop"], 1)
	assert.Empty(t, fake.Sent["https://push.example/bob"], "another person's device is never pushed")
	assert.Equal(t, 2, store.Count(), "the gone laptop is forgotten, the phone and bob stay")
	var p service.Payload
	require.NoError(t, json.Unmarshal(fake.Sent["https://push.example/alice-phone"][0], &p))
	assert.Equal(t, "/t/HERO-1", p.URL)
}

func TestService_NotifyUser_OffWithoutKeys(t *testing.T) {
	svc, _, fake := newSvc(t, false)
	require.NoError(t, svc.NotifyUser(context.Background(), "alice", service.Payload{Title: "T"}))
	assert.Zero(t, fake.Total())
}

// DeliverToUser is what a caller needing proof of delivery reads: a person
// with no devices is not an error, and not a delivery either.
func TestService_DeliverToUser_CountsRealDeliveries(t *testing.T) {
	svc, _, fake := newSvc(t, true)
	res, err := svc.DeliverToUser(context.Background(), "alice", service.Payload{Title: "T"})
	require.NoError(t, err)
	assert.Zero(t, res.Sent, "no devices: nothing delivered")

	_, err = svc.Subscribe(tenant.Set(context.Background(), "alice"), "alice", in("https://push.example/phone"))
	require.NoError(t, err)
	_, err = svc.Subscribe(tenant.Set(context.Background(), "alice"), "alice", in("https://push.example/old"))
	require.NoError(t, err)
	fake.Status["https://push.example/old"] = 410
	res, err = svc.DeliverToUser(context.Background(), "alice", service.Payload{Title: "T"})
	require.NoError(t, err)
	assert.Equal(t, 1, res.Sent)
	assert.Equal(t, 1, res.Gone)

	off, _, _ := newSvc(t, false)
	res, err = off.DeliverToUser(context.Background(), "alice", service.Payload{Title: "T"})
	require.NoError(t, err)
	assert.Zero(t, res.Sent, "push off: nothing delivered")
}
