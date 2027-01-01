package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestBuild_TwoPerHead(t *testing.T) {
	d := &Delivery{}
	ask := func(sha string) (bson.ObjectID, error) {
		b := &HandBuild{ID: bson.NewObjectID(), Repo: "acme/app", Number: 7, SHA: sha, State: BuildAsked}
		return b.ID, d.AddBuild(b, nil)
	}
	for range MaxHandBuilds {
		id, err := ask("a")
		require.NoError(t, err)
		require.NoError(t, d.TakeBuild(id, 1, 2, "failure", d.UpdatedAt))
		assert.ErrorIs(t, d.TakeBuild(id, 1, 2, "failure", d.UpdatedAt), ErrGone, "one look takes it")
	}
	_, err := ask("a")
	assert.ErrorIs(t, err, ErrBuildsUsed)
	_, err = ask("b")
	require.NoError(t, err)
	_, err = ask("a")
	assert.ErrorIs(t, err, ErrBuildsUsed, "the count stays with the head when it comes back")
}

func TestBuild_ARefusedOneIsNotCounted(t *testing.T) {
	d := &Delivery{}
	for range 3 {
		b := &HandBuild{ID: bson.NewObjectID(), Repo: "acme/app", Number: 7, SHA: "a", State: BuildAsked}
		require.NoError(t, d.AddBuild(b, nil))
		require.NoError(t, d.RefuseBuild(b.ID, "a build is running"))
	}
}
