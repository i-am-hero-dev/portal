package views

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tenants"
	"iamhero.dev/internal/tenants/model"
)

// The names of tenants and people are text somebody typed.
func TestTenantPages_EscapeNames(t *testing.T) {
	const evil = `<img src=x onerror=alert(1)>`
	id := bson.NewObjectID()
	list := []tenants.SharedTenant{{ID: id.Hex(), Name: evil, Role: model.RoleOwner, Members: []model.Member{{UserID: id, Role: model.RoleOwner}}}}
	var b bytes.Buffer
	require.NoError(t, TenantsPage(NewTenants(list, map[string]string{id.Hex(): evil}, id.Hex())).Render(t.Context(), &b))
	require.NoError(t, NewLink(NewLinkData(&model.Invite{TenantID: id, TenantName: evil}, "https://example.com/invite?t=x")).Render(t.Context(), &b))
	for _, s := range []tenants.InviteState{tenants.InviteOpen, tenants.InviteMember} {
		require.NoError(t, InvitePage(&InviteData{View: tenants.InviteView{State: s, TenantName: evil}, Inviter: evil, Email: evil, SignedIn: true}).Render(t.Context(), &b))
	}
	require.NotContains(t, b.String(), "<img src=x")
	require.Contains(t, b.String(), "&lt;img src=x")
}

// A link somebody took cannot be revoked, so the page does not offer it.
func TestTenantsPage_TakenLinkHasNoRevoke(t *testing.T) {
	id, by := bson.NewObjectID(), bson.NewObjectID()
	free, taken := bson.NewObjectID(), bson.NewObjectID()
	list := []tenants.SharedTenant{{ID: id.Hex(), Name: "Team", Role: model.RoleOwner, Invites: []model.Invite{{ID: free}, {ID: taken, UsedBy: &by}}}}
	var b bytes.Buffer
	require.NoError(t, TenantsPage(NewTenants(list, nil, id.Hex())).Render(t.Context(), &b))
	require.Contains(t, b.String(), "invite-revoke-"+free.Hex())
	require.Contains(t, b.String(), "invite-row-"+taken.Hex())
	require.NotContains(t, b.String(), "invite-revoke-"+taken.Hex())
	require.Contains(t, b.String(), "TAKEN")
}

// The owner can remove the others, a member can only leave, and nobody else is
// offered anything.
func TestTenantsPage_RemoveAndLeave(t *testing.T) {
	id, owner, bob, carol := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	page := func(viewer bson.ObjectID, role model.Role) string {
		list := []tenants.SharedTenant{{ID: id.Hex(), Name: "Team", Role: role, Members: []model.Member{
			{UserID: owner, Role: model.RoleOwner}, {UserID: bob, Role: model.RoleMember}, {UserID: carol, Role: model.RoleMember},
		}}}
		var b bytes.Buffer
		require.NoError(t, TenantsPage(NewTenants(list, nil, viewer.Hex())).Render(t.Context(), &b))
		return b.String()
	}
	of := func(u bson.ObjectID) string { return "/members/" + u.Hex() + `"` }
	mine := page(owner, model.RoleOwner)
	require.Contains(t, mine, of(bob))
	require.Contains(t, mine, of(carol))
	require.NotContains(t, mine, of(owner))
	require.NotContains(t, mine, "/leave")
	theirs := page(bob, model.RoleMember)
	require.NotContains(t, theirs, "/members/")
	require.Contains(t, theirs, "/settings/tenants/"+id.Hex()+"/leave")
}
