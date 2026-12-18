package handlers

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/actor"
)

// A session header splits one token into per-session actors; a bad value
// is dropped, not repaired.
func TestActorID_SessionHeader(t *testing.T) {
	tok := &model.Token{ID: bson.NewObjectID()}
	require.Equal(t, tok.ID.Hex(), actorID(tok, ""))
	require.Equal(t, tok.ID.Hex()+"#a1b2c3-4242", actorID(tok, "a1b2c3-4242"))
	require.Equal(t, tok.ID.Hex(), actorID(tok, "bad value!"))
	require.Equal(t, " · session a1b2c3-4242", sessionSuffix("a1b2c3-4242"))
	require.Empty(t, sessionSuffix("<script>"))
	require.Equal(t, tok.ID.Hex(), actor.Actor{ID: actorID(tok, "x1")}.KeyID())
}
