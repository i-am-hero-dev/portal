package handlers

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/apitoken/model"
)

func TestActorName_KeyAndMachine(t *testing.T) {
	id, err := bson.ObjectIDFromHex("6b19c7748300000000009a1c")
	assert.NoError(t, err)
	tok := &model.Token{ID: id, Name: "MCP · Claude Code (iamhero)"}

	assert.Equal(t, "MCP · Claude Code (iamhero) · key 009a1c @ worklaptop", actorName(tok, " worklaptop "))
	// No machine known: only the actor and the key, no empty "@".
	assert.Equal(t, "MCP · Claude Code (iamhero) · key 009a1c", actorName(tok, ""))
	for _, bad := range []string{"<img src=x>", "a b", "line\nbreak", "x" + string(make([]byte, 40))} {
		assert.Equal(t, "MCP · Claude Code (iamhero) · key 009a1c", actorName(tok, bad), bad)
	}
}

// In a shared tenant the other members read the name with every comment,
// claim and status change: the key's own name and the machine stay out of it.
func TestActorName_SharedTenantNamesNeitherKeyNorMachine(t *testing.T) {
	id, err := bson.ObjectIDFromHex("6b19c7748300000000009a1c")
	assert.NoError(t, err)
	tok := &model.Token{ID: id, TenantID: "team", UserID: "alice", Name: "alice-laptop hook"}
	assert.Equal(t, "a member's agent · key 009a1c", actorName(tok, "alice-laptop"))

	tok.TenantID = "alice"
	assert.Equal(t, "alice-laptop hook · key 009a1c @ alice-laptop", actorName(tok, "alice-laptop"))
}
