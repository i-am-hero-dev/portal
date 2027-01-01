package service_test

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tenants"
	"iamhero.dev/internal/tenants/mocks"
	"iamhero.dev/internal/tenants/model"
	"iamhero.dev/internal/tenants/service"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// A used or expired link says only that: nothing of its tenant, and joining by
// it writes nothing (the storage mock expects no write).
func TestLookAndJoin_DeadLink(t *testing.T) {
	me, other, joined := bson.NewObjectID(), bson.NewObjectID(), utc.Now()
	for name, tc := range map[string]struct {
		inv  model.Invite
		want tenants.InviteState
	}{
		"joined by another": {model.Invite{ExpiresAt: joined.Add(time.Hour), UsedBy: &other, JoinedAt: &joined}, tenants.InviteUsed},
		"expired":           {model.Invite{ExpiresAt: joined.Add(-time.Minute)}, tenants.InviteExpired},
	} {
		t.Run(name, func(t *testing.T) {
			token := strings.Repeat("ab", 32)
			hash := sha256.Sum256([]byte(token))
			store := mocks.NewStorage(t)
			team := &model.Tenant{ID: bson.NewObjectID(), Name: "Acme team"}
			tc.inv.TenantID = team.ID
			store.EXPECT().InviteByHash(mock.Anything, hex.EncodeToString(hash[:])).Return(&tc.inv, nil)
			store.EXPECT().Get(mock.Anything, team.ID).Return(team, nil)
			store.EXPECT().MemberRole(mock.Anything, team.ID, me).Return("", errx.NotFound("not a member"))
			svc, err := service.New(store)
			require.NoError(t, err)
			seen, err := svc.LookInvite(t.Context(), token, me.Hex())
			require.NoError(t, err)
			tried, err := svc.Join(t.Context(), token, me.Hex())
			require.NoError(t, err)
			for _, v := range []*tenants.InviteView{seen, tried} {
				assert.Equal(t, &tenants.InviteView{State: tc.want}, v)
			}
		})
	}
}

// The open links of a tenant are read for its owner only.
func TestShared_OpenLinksAreTheOwners(t *testing.T) {
	me := bson.NewObjectID()
	mine, other := model.Tenant{ID: bson.NewObjectID(), Name: "Acme team"}, model.Tenant{ID: bson.NewObjectID(), Name: "Other team"}
	store := mocks.NewStorage(t)
	store.EXPECT().MembershipsOf(mock.Anything, me).Return([]model.Member{
		{TenantID: me, UserID: me, Role: model.RoleOwner}, {TenantID: mine.ID, UserID: me, Role: model.RoleOwner}, {TenantID: other.ID, UserID: me, Role: model.RoleMember},
	}, nil)
	store.EXPECT().ByIDs(mock.Anything, []bson.ObjectID{me, mine.ID, other.ID}).Return([]model.Tenant{{ID: me, Personal: true}, mine, other}, nil)
	store.EXPECT().MembersOfAll(mock.Anything, []bson.ObjectID{mine.ID, other.ID}).Return(nil, nil)
	store.EXPECT().OpenInvites(mock.Anything, []bson.ObjectID{mine.ID}, mock.Anything).Return([]model.Invite{{TenantID: mine.ID}}, nil)
	svc, err := service.New(store)
	require.NoError(t, err)
	list, err := svc.Shared(t.Context(), me.Hex())
	require.NoError(t, err)
	require.Len(t, list, 2)
	for _, got := range list {
		assert.Len(t, got.Invites, map[string]int{mine.ID.Hex(): 1, other.ID.Hex(): 0}[got.ID], got.Name)
	}
}
