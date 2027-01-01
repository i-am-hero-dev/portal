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

// The new user push reaches only the owner's account's devices, even when the
// call comes with no tenant in the context (the waiter's activity), and says
// the email and country, nothing else.
func TestService_NewUser_PushesTheOwnerAccountOnly(t *testing.T) {
	svc, _, fake := newSvc(t, true)
	_, err := svc.Subscribe(tenant.Set(context.Background(), "owner"), "owner", in("https://push.example/owner"))
	require.NoError(t, err)
	_, err = svc.Subscribe(tenant.Set(context.Background(), "other"), "other", in("https://push.example/other"))
	require.NoError(t, err)

	require.NoError(t, svc.NewUser(context.Background(), "owner", "u9", "new@example.com", "UA"))

	require.Equal(t, 1, fake.Total(), "only the owner's device")
	var p service.Payload
	require.NoError(t, json.Unmarshal(fake.Sent["https://push.example/owner"][0], &p))
	assert.Equal(t, "New user signed up", p.Title)
	assert.Equal(t, "new@example.com · UA", p.Body)
	assert.Equal(t, "/", p.URL)
	assert.Equal(t, "signup-u9", p.Tag)
}
