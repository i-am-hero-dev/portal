package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tenants"
	"iamhero.dev/internal/tenants/model"
	"iamhero.dev/pkg/errx"
)

var _ tenants.Inviter = (*Service)(nil)

const (
	// maxTenantName keeps a name readable in the switcher's chip.
	maxTenantName = 60
	// maxShared and maxInvites stop a script from filling the database and
	// the page; a person never gets near them.
	maxShared  = 20 // shared tenants one person owns
	maxInvites = 20 // open links of one tenant
)

// inviteToken is 256 random bits in hex; anything else is no link of ours and
// is not looked up.
var inviteToken = regexp.MustCompile(`^[0-9a-f]{64}$`)

const onlyOwnerInvites = "Only the owner of a shared tenant can invite people to it"

// hintLen is how much of the token the owner's list shows.
const hintLen = 6

// OnPeopleChange sets who is told that a person's tenants page changed (its
// members or its open links). f gets the id of the person.
func (s *Service) OnPeopleChange(f func(userID string)) { s.changed = f }

// tellMembers says to every member that the tenant's page changed. The change
// is stored already, so a failure here only delays the open pages.
func (s *Service) tellMembers(ctx context.Context, tenantID string) {
	if s.changed == nil {
		return
	}
	ids, err := s.MemberIDs(ctx, tenantID)
	if err != nil {
		return // the pages poll as well
	}
	for _, id := range ids {
		s.changed(id)
	}
}

// CreateShared implements tenants.Inviter.
func (s *Service) CreateShared(ctx context.Context, userID, name string) (string, error) {
	uid, err := bson.ObjectIDFromHex(userID)
	if err != nil {
		return "", errx.Validation("user id is not valid")
	}
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", errx.Validation("Give the tenant a name").On("name")
	case utf8.RuneCountInString(name) > maxTenantName:
		return "", errx.Validation(fmt.Sprintf("The name can have at most %d characters", maxTenantName)).On("name")
	case !utf8.ValidString(name) || strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }):
		return "", errx.Validation("The name has a character that cannot be shown").On("name")
	}
	owned, err := s.store.OwnedBy(ctx, uid)
	if err != nil {
		return "", err
	}
	if len(owned) > maxShared { // the personal tenant is one of them
		return "", errx.Validation(fmt.Sprintf("You own %d shared tenants, that is the most one person can have", maxShared)).On("name")
	}
	t := &model.Tenant{ID: bson.NewObjectID(), Name: name, OwnerID: uid, CreatedAt: s.timeFn()}
	if err := s.store.CreateShared(ctx, t); err != nil {
		return "", err
	}
	s.tellMembers(ctx, t.TenantID())
	return t.TenantID(), nil
}

// Shared implements tenants.Inviter.
func (s *Service) Shared(ctx context.Context, userID string) ([]tenants.SharedTenant, error) {
	choices, err := s.Choices(ctx, userID)
	if err != nil {
		return nil, err
	}
	var out []tenants.SharedTenant
	var all, owned []bson.ObjectID
	at := map[bson.ObjectID]int{} // where each tenant is in out
	for _, c := range choices {
		if c.Personal {
			continue
		}
		tid, idErr := bson.ObjectIDFromHex(c.ID)
		if idErr != nil {
			return nil, fmt.Errorf("tenant id %q: %w", c.ID, idErr)
		}
		at[tid], all = len(out), append(all, tid)
		if c.Role == model.RoleOwner {
			owned = append(owned, tid)
		}
		out = append(out, tenants.SharedTenant{ID: c.ID, Name: c.Name, Role: c.Role})
	}
	members, err := s.store.MembersOfAll(ctx, all)
	if err != nil {
		return nil, err
	}
	for _, m := range members {
		t := &out[at[m.TenantID]]
		t.Members = append(t.Members, m)
	}
	invites, err := s.store.OpenInvites(ctx, owned, s.timeFn())
	if err != nil {
		return nil, err
	}
	for i := range invites {
		t := &out[at[invites[i].TenantID]]
		by := invites[i].UsedBy
		if by != nil && slices.ContainsFunc(t.Members, func(m model.Member) bool { return m.UserID == *by }) {
			continue // they are in: only the note about it is missing
		}
		t.Invites = append(t.Invites, invites[i])
	}
	return out, nil
}

// ownedShared is the gate of everything only an owner may do, with refusal as the answer to others. A
// tenant the person is not in answers like one where they are only a member.
func (s *Service) ownedShared(ctx context.Context, tenantID, userID, refusal string) (t *model.Tenant, uid bson.ObjectID, err error) {
	refused := errx.Forbidden(refusal)
	tid, terr := bson.ObjectIDFromHex(tenantID)
	uid, uerr := bson.ObjectIDFromHex(userID)
	if terr != nil || uerr != nil {
		return nil, uid, refused
	}
	role, err := s.store.MemberRole(ctx, tid, uid)
	if errx.HTTPStatus(err) == http.StatusNotFound || (err == nil && role != model.RoleOwner) {
		return nil, uid, refused
	}
	if err != nil {
		return nil, uid, err
	}
	if t, err = s.store.Get(ctx, tid); err != nil {
		return nil, uid, err
	}
	if t.Personal {
		return nil, uid, errx.Forbidden("Your personal tenant cannot be shared: create a shared tenant and invite people there")
	}
	return t, uid, nil
}

// Invite implements tenants.Inviter.
func (s *Service) Invite(ctx context.Context, tenantID, userID string) (string, *model.Invite, error) {
	t, uid, err := s.ownedShared(ctx, tenantID, userID, onlyOwnerInvites)
	if err != nil {
		return "", nil, err
	}
	open, err := s.store.OpenInvites(ctx, []bson.ObjectID{t.ID}, s.timeFn())
	if err != nil {
		return "", nil, err
	}
	free := slices.DeleteFunc(open, func(i model.Invite) bool { return i.UsedBy != nil })
	if len(free) >= maxInvites {
		return "", nil, errx.Validation(fmt.Sprintf("%d invite links are open. Revoke one to make another", maxInvites))
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, fmt.Errorf("invite token: %w", err)
	}
	token, now := hex.EncodeToString(raw), s.timeFn()
	inv := &model.Invite{
		ID: bson.NewObjectID(), TokenHash: hashToken(token), Hint: token[:hintLen],
		TenantID: t.ID, TenantName: t.Name, CreatedBy: uid, CreatedAt: now, ExpiresAt: now.Add(model.InviteTTL),
	}
	if err := s.store.InsertInvite(ctx, inv); err != nil {
		return "", nil, err
	}
	s.notify(userID)
	return token, inv, nil
}

// CancelInvite implements tenants.Inviter.
func (s *Service) CancelInvite(ctx context.Context, tenantID, userID, inviteID string) error {
	t, _, err := s.ownedShared(ctx, tenantID, userID, onlyOwnerInvites)
	if err != nil {
		return err
	}
	id, err := bson.ObjectIDFromHex(inviteID)
	if err != nil {
		return errx.NotFound("This invite link does not exist")
	}
	if err := s.store.DeleteInvite(ctx, t.ID, id); err != nil {
		return err
	}
	s.notify(userID)
	return nil
}

func (s *Service) notify(userID string) {
	if s.changed != nil {
		s.changed(userID)
	}
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
