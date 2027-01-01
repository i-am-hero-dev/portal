package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/room"
	"iamhero.dev/internal/room/model"
	"iamhero.dev/pkg/actor"
)

// What is said in a room is shared; which machine and session said it is known
// to its person only.
func TestSharedTenant_LineHidesMachineFromOthers(t *testing.T) {
	svc, ctx := newSvc(t, newMemStore(), "DEMO"), ctx1
	alice, bob := actor.WithOwner(ctx, "alice"), actor.WithOwner(ctx, "bob")
	in := postAs("DEMO", "tests are green", idOf("a"))
	in.Machine = "alice-laptop"
	_, err := svc.Post(alice, in)
	require.NoError(t, err)

	mine, err := svc.Read(alice, &room.ReadInput{Room: "DEMO"})
	require.NoError(t, err)
	require.Len(t, mine, 1)
	assert.Equal(t, "alice-laptop", mine[0].Machine)
	assert.NotEqual(t, model.OthersAgent, mine[0].Author)
	assert.Equal(t, idOf("a"), mine[0].AuthorSession)

	theirs, err := svc.Read(bob, &room.ReadInput{Room: "DEMO"})
	require.NoError(t, err)
	require.Len(t, theirs, 1)
	assert.Equal(t, "tests are green", theirs[0].Text)
	assert.Equal(t, model.OthersAgent, theirs[0].Author, "the label is the session's name")
	assert.Empty(t, theirs[0].Machine+theirs[0].AuthorSession)

	// A line a person writes on the page is not "you" to the others.
	line, _, err := svc.PostAsOwner(alice, &room.OwnerInput{Room: "DEMO", Text: "please check", Author: "Alice"})
	require.NoError(t, err)
	assert.Equal(t, "alice", line.OwnerID)
	theirs, err = svc.Read(bob, &room.ReadInput{Room: "DEMO"})
	require.NoError(t, err)
	require.Len(t, theirs, 2)
	assert.True(t, theirs[1].Others)
	assert.Equal(t, model.OtherMember, theirs[1].Author)
	_, err = svc.RetryOwnerLine(bob, "DEMO", line.ID.Hex())
	require.Error(t, err, "bob's agents would read it as his request")
	_, err = svc.RetryOwnerLine(alice, "DEMO", line.ID.Hex())
	require.NoError(t, err)
}
