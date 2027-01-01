//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// A runner's later file of the same name replaces its earlier one, so
// repeated check runs do not fill the task's cap; the owner's file of that
// name stays.
func TestReplace_SameAuthorSameNameOnly(t *testing.T) {
	s := newSvc(t)
	ctx := ctxFor("t1")
	owner := actor.Set(tenant.Set(context.Background(), "t1"), actor.Actor{ID: "u", Type: actor.TypeUser, Name: "you"})
	task := bson.NewObjectID()
	img := pngBytes(t)

	_, err := s.Add(owner, task, "shot.png", img)
	require.NoError(t, err)
	for range 3 {
		_, err = s.Replace(ctx, task, "shot.png", img)
		require.NoError(t, err)
	}
	list, err := s.List(ctx, task)
	require.NoError(t, err)
	require.Len(t, list, 2, "the owner's file and one runner file")
	authors := []string{list[0].Author, list[1].Author}
	require.ElementsMatch(t, []string{"you", "bot"}, authors)

	// At the cap a replacement still goes in: the old file leaves first.
	for i := len(list); i < attachment.MaxPerTask; i++ {
		_, err = s.Add(owner, task, "other.png", img)
		require.NoError(t, err)
	}
	_, err = s.Replace(ctx, task, "shot.png", img)
	require.NoError(t, err)
}
