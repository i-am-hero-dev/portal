package apps

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	appmocks "iamhero.dev/internal/apps/mocks"
	authmodel "iamhero.dev/internal/auth/model"
	"iamhero.dev/pkg/tenant"
)

// Names come from the user records, sorted; a member with no name or no
// readable record is "member", never an e-mail address.
func TestPeopleDirectory_Members(t *testing.T) {
	tenants, users := appmocks.NewMemberLister(t), appmocks.NewUserFinder(t)
	tenants.EXPECT().MemberIDs(mock.Anything, "t1").Return([]string{"u1", "u2", "u3", "u4"}, nil)
	for id, u := range map[string]*authmodel.User{
		"u1": {DisplayName: "  Zoe "},
		"u2": {DisplayName: "alice"},
		"u3": {Email: "private@example.com"},
	} {
		users.EXPECT().FindByID(mock.Anything, id).Return(u, nil)
	}
	users.EXPECT().FindByID(mock.Anything, "u4").Return(nil, errors.New("gone"))
	d := &peopleDirectory{tenants: tenants, users: users, log: zap.NewNop()}
	got, err := d.Members(tenant.Set(context.Background(), "t1"))
	require.NoError(t, err)
	names := make([]string, 0, len(got))
	for _, p := range got {
		names = append(names, p.Name)
	}
	assert.Equal(t, []string{"alice", "member", "member", "Zoe"}, names)
}
