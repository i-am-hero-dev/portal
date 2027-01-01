package service_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/project"
	"iamhero.dev/pkg/actor"
)

func agentCtx() context.Context {
	return actor.Set(ownerCtx(), actor.Actor{ID: "tok1", Type: actor.TypeAgent, Name: "goals interview"})
}

func TestPRDService_ProposePRD_StoresDraftOnly(t *testing.T) {
	svc, store := newPRDService(t, "current")
	p, err := svc.ProposePRD(agentCtx(), bson.NewObjectID().Hex(), " draft text ", "added users")
	require.NoError(t, err)

	assert.Equal(t, "current", p.PRD, "the PRD itself is unchanged")
	assert.Empty(t, store.set)
	require.NotNil(t, store.draft)
	assert.Equal(t, "draft text", store.draft.Text)
	assert.Equal(t, "added users", store.draft.Note)
	assert.Equal(t, "goals interview", store.draft.AuthorName)
	assert.Equal(t, string(actor.TypeAgent), store.draft.AuthorType)
}

func TestPRDService_ProposePRD_NewDraftReplacesOld(t *testing.T) {
	svc, store := newPRDService(t, "")
	id := bson.NewObjectID().Hex()
	_, err := svc.ProposePRD(agentCtx(), id, "first", "")
	require.NoError(t, err)
	_, err = svc.ProposePRD(agentCtx(), id, "second", "")
	require.NoError(t, err)
	assert.Equal(t, "second", store.draft.Text)
}

func TestPRDService_ProposePRD_Validation(t *testing.T) {
	svc, _ := newPRDService(t, "")
	_, err := svc.ProposePRD(agentCtx(), bson.NewObjectID().Hex(), "  ", "")
	require.ErrorIs(t, err, project.ErrPRDDraftEmpty)
}

func TestPRDService_AcceptPRDDraft_MakesVersion(t *testing.T) {
	svc, store := newPRDService(t, "old")
	id := bson.NewObjectID().Hex()
	_, err := svc.ProposePRD(agentCtx(), id, "new from interview", "users and revenue")
	require.NoError(t, err)

	p, err := svc.AcceptPRDDraft(ownerCtx(), id, store.draft.Token())
	require.NoError(t, err)
	assert.Equal(t, "new from interview", p.PRD)
	assert.Nil(t, p.PRDDraft)
	assert.Nil(t, store.draft, "the draft is gone")
	require.Len(t, store.versions, 1)
	v := store.versions[0]
	assert.Equal(t, string(actor.TypeUser), v.AuthorType, "author is the owner who accepted")
	assert.Equal(t, "accepted draft from goals interview: users and revenue", v.Reason)
}

func TestPRDService_AcceptPRDDraft_LongNoteFitsReason(t *testing.T) {
	svc, store := newPRDService(t, "")
	id := bson.NewObjectID().Hex()
	_, err := svc.ProposePRD(agentCtx(), id, "text", strings.Repeat("n", 300))
	require.NoError(t, err)
	_, err = svc.AcceptPRDDraft(ownerCtx(), id, store.draft.Token())
	require.NoError(t, err)
	require.Len(t, store.versions, 1)
	assert.Len(t, []rune(store.versions[0].Reason), 300)
}

func TestPRDService_RejectPRDDraft_KeepsPRD(t *testing.T) {
	svc, store := newPRDService(t, "keep")
	id := bson.NewObjectID().Hex()
	_, err := svc.ProposePRD(agentCtx(), id, "drop me", "")
	require.NoError(t, err)
	p, err := svc.RejectPRDDraft(ownerCtx(), id, store.draft.Token())
	require.NoError(t, err)
	assert.Equal(t, "keep", p.PRD)
	assert.Nil(t, store.draft)
	assert.Empty(t, store.versions)
}

func TestPRDService_DraftActions_OwnerOnlyAndNeedDraft(t *testing.T) {
	svc, store := newPRDService(t, "")
	id := bson.NewObjectID().Hex()

	_, err := svc.AcceptPRDDraft(ownerCtx(), id, "1")
	require.ErrorIs(t, err, project.ErrPRDNoDraft)

	_, err = svc.ProposePRD(agentCtx(), id, "x", "")
	require.NoError(t, err)
	tok := store.draft.Token()
	_, err = svc.AcceptPRDDraft(agentCtx(), id, tok)
	require.ErrorIs(t, err, project.ErrPRDOwnerOnly, "an agent cannot accept its own draft")
	_, err = svc.RejectPRDDraft(agentCtx(), id, tok)
	require.ErrorIs(t, err, project.ErrPRDOwnerOnly)
}

// The owner read draft A; a new proposal B arrived before the click.
// Accepting with A's token is refused and B stays for review.
func TestPRDService_AcceptPRDDraft_ReplacedDraftRefused(t *testing.T) {
	svc, store := newPRDService(t, "old")
	id := bson.NewObjectID().Hex()
	_, err := svc.ProposePRD(agentCtx(), id, "draft A", "")
	require.NoError(t, err)
	seen := store.draft.Token()
	_, err = svc.ProposePRD(agentCtx(), id, "draft B", "")
	require.NoError(t, err)

	_, err = svc.AcceptPRDDraft(ownerCtx(), id, seen)
	require.ErrorIs(t, err, project.ErrPRDDraftChanged)
	_, err = svc.RejectPRDDraft(ownerCtx(), id, seen)
	require.ErrorIs(t, err, project.ErrPRDDraftChanged)
	assert.Equal(t, "old", store.prd)
	require.NotNil(t, store.draft)
	assert.Equal(t, "draft B", store.draft.Text)
}
