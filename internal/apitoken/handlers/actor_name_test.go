package handlers

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/apitoken/model"
)

func TestActorName_KeyAndMachine(t *testing.T) {
	id, err := bson.ObjectIDFromHex("6b19c77483c71da8d83f9a1c")
	assert.NoError(t, err)
	tok := &model.Token{ID: id, Name: "MCP · Claude Code (iamhero)"}

	assert.Equal(t, "MCP · Claude Code (iamhero) · key 3f9a1c @ worklaptop", actorName(tok, " worklaptop "))
	// No machine known: only the actor and the key, no empty "@".
	assert.Equal(t, "MCP · Claude Code (iamhero) · key 3f9a1c", actorName(tok, ""))
	for _, bad := range []string{"<img src=x>", "a b", "line\nbreak", "x" + string(make([]byte, 40))} {
		assert.Equal(t, "MCP · Claude Code (iamhero) · key 3f9a1c", actorName(tok, bad), bad)
	}
}
