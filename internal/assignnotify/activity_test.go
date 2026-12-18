package assignnotify

import (
	"context"
	"encoding/base64"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/push/service"
	"iamhero.dev/internal/push/testutil"
	taskpkg "iamhero.dev/internal/task"
	"iamhero.dev/pkg/tenant"
)

type fakeMembers struct {
	in  map[string]bool // "tenant|user"
	err error
}

func (f *fakeMembers) IsMember(_ context.Context, tenantID, userID string) (bool, error) {
	return tenantID == userID || f.in[tenantID+"|"+userID], f.err
}

func pushWithDevice(t *testing.T, deviceTenant, user string) (*service.Service, *testutil.FakeSender) {
	t.Helper()
	store, fake := &testutil.MemStore{}, &testutil.FakeSender{Status: map[string]int{}}
	svc := service.New(store, fake, "PUBKEY", zap.NewNop())
	b := func(n int) string { return base64.RawURLEncoding.EncodeToString(make([]byte, n)) }
	_, err := svc.Subscribe(tenant.Set(context.Background(), deviceTenant), user,
		service.SubscribeInput{Endpoint: "https://push.example/phone", P256dh: b(65), Auth: b(16), UserAgent: "test"})
	require.NoError(t, err)
	return svc, fake
}

// The assignee's phone is registered in their personal tenant B, the task is
// in tenant A. While they are a member of A the push goes; once they are
// removed from A (between the change and the delivery) nothing is sent, even
// though the phone is still registered.
func TestActivity_RemovedFromTheTasksTenant_NothingIsSent(t *testing.T) {
	svc, fake := pushWithDevice(t, "bob", "bob")
	members := &fakeMembers{in: map[string]bool{"teamA|bob": true}}
	a := &Activity{Push: svc, Members: members, Log: zap.NewNop()}
	n := Notice{Kind: KindAssigned, AssigneeID: "bob", TenantID: "teamA", TaskKey: "HERO-7", Title: "Secret plan"}

	require.NoError(t, a.Run(context.Background(), n))
	assert.Equal(t, 1, fake.Total(), "a member is notified")

	delete(members.in, "teamA|bob") // removed before the next notice is delivered
	require.NoError(t, a.Run(context.Background(), n))
	assert.Equal(t, 1, fake.Total(), "no second push after the removal")
}

// A task in the assignee's own personal tenant needs no registry row, and a
// notice with no tenant (started before the field existed) is dropped.
func TestActivity_PersonalTenantAndMissingTenant(t *testing.T) {
	svc, fake := pushWithDevice(t, "bob", "bob")
	a := &Activity{Push: svc, Members: &fakeMembers{}, Log: zap.NewNop()}

	require.NoError(t, a.Run(context.Background(), Notice{Kind: KindComment, AssigneeID: "bob", TenantID: "bob", TaskKey: "HERO-1"}))
	assert.Equal(t, 1, fake.Total())

	require.NoError(t, a.Run(context.Background(), Notice{Kind: KindComment, AssigneeID: "bob", TaskKey: "HERO-1"}))
	assert.Equal(t, 1, fake.Total(), "unknown tenant is not a membership")
}

// A registry that cannot answer fails the attempt (Temporal retries it) and
// sends nothing.
func TestActivity_RegistryDown_FailsClosed(t *testing.T) {
	svc, fake := pushWithDevice(t, "bob", "bob")
	a := &Activity{Push: svc, Members: &fakeMembers{err: errors.New("mongo down")}, Log: zap.NewNop()}
	err := a.Run(context.Background(), Notice{Kind: KindAssigned, AssigneeID: "bob", TenantID: "teamA", TaskKey: "HERO-1"})
	require.Error(t, err)
	assert.Zero(t, fake.Total())
}

// Decide stamps the task's tenant on the notice.
func TestDecide_CarriesTheTasksTenant(t *testing.T) {
	tk := assigned("alice")
	tk.TenantID = "teamA"
	n, ok := Decide(asPerson("bob"), taskpkg.Change{Kind: taskpkg.ChangeAssignee, To: "alice", Task: tk})
	require.True(t, ok)
	assert.Equal(t, "teamA", n.TenantID)
}
