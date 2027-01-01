package views

import (
	"strconv"

	"iamhero.dev/internal/tenants"
	"iamhero.dev/internal/tenants/model"
)

// dateLayout is how the page prints a moment; the column says UTC.
const dateLayout = "2006-01-02 15:04"

// memberLabel stands for a member whose name is not known. Their place in the
// list goes with it, so that two of them can be told apart.
const memberLabel = "member"

// TenantsData is Settings → Tenants.
type TenantsData struct{ Tenants []TenantCard }

// TenantCard is one shared tenant with its people.
type TenantCard struct {
	ID, Name string
	// Owner: the viewer owns it and may invite.
	Owner   bool
	Members []MemberRow
	Invites []InviteRow
}

// MemberRow is one person of a tenant.
type MemberRow struct {
	ID, Name      string
	Owner, You    bool
	Joined, RowID string
	// CanRemove: the viewer may take them out. CanLeave: it is the viewer, who
	// may go.
	CanRemove, CanLeave bool
}

// InviteRow is an open link; the link itself cannot be shown again. Taken: a
// person pressed Join, but the hub stopped before they became a member.
type InviteRow struct {
	ID, Hint, Created, Expires string
	Taken                      bool
}

// NewTenants builds the page for the viewer.
func NewTenants(list []tenants.SharedTenant, names map[string]string, viewer string) TenantsData {
	d := TenantsData{Tenants: make([]TenantCard, 0, len(list))}
	for i := range list {
		t := &list[i]
		card := TenantCard{ID: t.ID, Name: t.Name, Owner: t.Role == model.RoleOwner}
		for place, m := range t.Members {
			id := m.UserID.Hex()
			name := names[id]
			if name == "" {
				name = memberLabel + " " + strconv.Itoa(place+1)
			}
			member := m.Role != model.RoleOwner
			card.Members = append(card.Members, MemberRow{
				CanRemove: card.Owner && member, CanLeave: id == viewer && member,
				ID: id, Name: name, Owner: m.Role == model.RoleOwner, You: id == viewer,
				Joined: m.JoinedAt.UTC().Format(dateLayout), RowID: "member-" + t.ID + "-" + id,
			})
		}
		for j := range t.Invites {
			inv := &t.Invites[j]
			card.Invites = append(card.Invites, InviteRow{
				ID: inv.ID.Hex(), Hint: inv.Hint, Taken: inv.UsedBy != nil,
				Created: inv.CreatedAt.UTC().Format(dateLayout), Expires: inv.ExpiresAt.UTC().Format(dateLayout),
			})
		}
		d.Tenants = append(d.Tenants, card)
	}
	return d
}

// LinkData is a new invite link, shown once.
type LinkData struct{ ID, Tenant, URL, Expires string }

// NewLinkData builds the panel of a link that was just made.
func NewLinkData(inv *model.Invite, url string) LinkData {
	return LinkData{ID: inv.ID.Hex(), Tenant: inv.TenantName, URL: url, Expires: inv.ExpiresAt.UTC().Format(dateLayout)}
}

// InviteData is the page behind an invite link.
type InviteData struct {
	View     tenants.InviteView
	Token    string
	SignedIn bool
	// Email is the account the visitor is signed in with.
	Email string
	// Inviter is the name of the person who made the link ("" = not known).
	Inviter string
}

func (d *InviteData) title() string {
	switch d.View.State {
	case tenants.InviteOpen:
		return "Join a shared tenant"
	case tenants.InviteMember:
		return "You are already in"
	case tenants.InviteExpired:
		return "This invite link expired"
	case tenants.InviteUsed:
		return "This invite link was used"
	}
	return "This invite link does not work"
}

// deadText says what a person with a dead link can do.
func (d *InviteData) deadText() string {
	switch d.View.State {
	case tenants.InviteExpired:
		return "An invite link works for 7 days. Ask the person who sent it for a new one."
	case tenants.InviteUsed:
		return "An invite link lets one person in, and somebody already joined with this one. Ask the person who sent it for a new one."
	}
	return "The link is not complete, or it was cancelled. Check that you copied all of it, or ask the person who sent it for a new one."
}
