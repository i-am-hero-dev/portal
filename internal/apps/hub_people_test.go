package apps

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	authmodel "iamhero.dev/internal/auth/model"
	"iamhero.dev/pkg/tenant"
)

type fakeTenants struct{ ids []string }

func (f fakeTenants) MemberIDs(context.Context, string) ([]string, error) { return f.ids, nil }

type fakeUsers map[string]*authmodel.User

func (f fakeUsers) FindByID(_ context.Context, id string) (*authmodel.User, error) {
	if u, ok := f[id]; ok {
		return u, nil
	}
	return nil, errors.New("gone")
}

// Names come from the user records, sorted; a member with no name or no
// readable record is "member", never an e-mail address.
func TestPeopleDirectory_Members(t *testing.T) {
	d := &peopleDirectory{
		tenants: fakeTenants{ids: []string{"u1", "u2", "u3", "u4"}},
		users: fakeUsers{
			"u1": {DisplayName: "  Zoe "},
			"u2": {DisplayName: "alice"},
			"u3": {Email: "private@example.com"},
		},
		log: zap.NewNop(),
	}
	got, err := d.Members(tenant.Set(context.Background(), "t1"))
	require.NoError(t, err)
	names := make([]string, 0, len(got))
	for _, p := range got {
		names = append(names, p.Name)
	}
	assert.Equal(t, []string{"alice", "member", "member", "Zoe"}, names)
}
