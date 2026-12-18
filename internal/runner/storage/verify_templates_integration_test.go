//go:build integration

package storage_test

import (
	"context"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

func find(list []proto.VerifyTemplate, name string) proto.VerifyTemplate {
	for i := range list {
		if list[i].Name == name {
			return list[i]
		}
	}
	return proto.VerifyTemplate{}
}

// HERO-285 S9: the owner's template replaces the built-in for that tenant
// only, each save is a new version past the built-in's, and removing it
// brings the built-in back.
func TestVerifyTemplates_VersionsAndTenants(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_verify_tpl")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewVerifyTemplateStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	u1 := tenant.Set(context.Background(), "u1")
	u2 := tenant.Set(context.Background(), "u2")

	v, err := store.Put(u1, "", &proto.VerifyTemplate{Name: "go", Image: "img:2", Commands: []string{"make check"}})
	require.NoError(t, err)
	assert.Equal(t, 2, v, "one past the built-in go@v1")
	v, err = store.Put(u1, "", &proto.VerifyTemplate{Name: "go", Image: "img:3", Commands: []string{"make check", "make lint"}})
	require.NoError(t, err)
	assert.Equal(t, 3, v)
	v, err = store.Put(u1, "", &proto.VerifyTemplate{Name: "jira-sync", Image: "img:j", Commands: []string{"true"}})
	require.NoError(t, err)
	assert.Equal(t, 1, v)

	l1, err := store.List(u1, "")
	require.NoError(t, err)
	assert.Equal(t, proto.VerifyTemplate{Name: "go", Version: 3, Image: "img:3", Commands: []string{"make check", "make lint"}, Own: true, Level: proto.LevelPrivate}, find(l1, "go"))
	assert.True(t, find(l1, "jira-sync").Own)

	l2, err := store.List(u2, "")
	require.NoError(t, err)
	assert.False(t, find(l2, "go").Own, "another tenant still has the built-in")
	assert.Empty(t, find(l2, "jira-sync").Name)

	require.NoError(t, store.Delete(u1, "", "go"))
	l1, err = store.List(u1, "")
	require.NoError(t, err)
	assert.Equal(t, 1, find(l1, "go").Version)
	assert.False(t, find(l1, "go").Own)
}

// HERO-286 S4: for a task of HERO the project template wins over the
// private one, the private over the shared; other projects do not see it.
func TestVerifyTemplates_Levels(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_verify_tpl_levels")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	// The HERO-285 index as prod has it: one row per tenant and name.
	_, err = ses.Collection("verify_templates").Indexes().CreateOne(context.Background(), mongo.IndexModel{
		Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "name", Value: 1}}, Options: options.Index().SetUnique(true),
	})
	require.NoError(t, err)
	// A HERO-285 row: no project field.
	_, err = ses.Collection("verify_templates").InsertOne(context.Background(), bson.D{
		{Key: "tenantID", Value: "u1"}, {Key: "name", Value: "old"}, {Key: "version", Value: 1}, {Key: "image", Value: "i"}, {Key: "commands", Value: bson.A{"x"}},
	})
	require.NoError(t, err)
	store := storage.NewVerifyTemplateStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	require.NoError(t, store.EnsureIndexes(context.Background()), "a second start finds the old index gone")
	u := tenant.Set(context.Background(), "u1")
	n, err := ses.Collection("verify_templates").CountDocuments(context.Background(), bson.D{{Key: "project", Value: ""}})
	require.NoError(t, err)
	assert.Equal(t, int64(1), n, "the old row now has project \"\"")
	_, err = store.Put(u, "", &proto.VerifyTemplate{Name: "old", Image: "i2", Commands: []string{"y"}})
	require.NoError(t, err)
	n, err = ses.Collection("verify_templates").CountDocuments(context.Background(), bson.D{{Key: "name", Value: "old"}})
	require.NoError(t, err)
	assert.Equal(t, int64(1), n, "saving it again updates the same row")
	require.NoError(t, store.Delete(u, "", "old"))

	l, err := store.List(u, "HERO")
	require.NoError(t, err)
	assert.Equal(t, proto.LevelShared, find(l, "go").Level)

	_, err = store.Put(u, "", &proto.VerifyTemplate{Name: "go", Image: "img:private", Commands: []string{"p"}})
	require.NoError(t, err)
	l, err = store.List(u, "HERO")
	require.NoError(t, err)
	assert.Equal(t, proto.LevelPrivate, find(l, "go").Level)

	_, err = store.Put(u, "HERO", &proto.VerifyTemplate{Name: "go", Image: "img:hero", Commands: []string{"h"}})
	require.NoError(t, err)
	l, err = store.List(u, "HERO")
	require.NoError(t, err)
	assert.Equal(t, "img:hero", find(l, "go").Image)
	assert.Equal(t, proto.LevelProject, find(l, "go").Level)
	assert.Equal(t, "HERO", find(l, "go").Project)

	_, err = store.Put(u, "HERO", &proto.VerifyTemplate{Name: "jira-sync", Image: "i", Secrets: []string{"JIRA_TOKEN"}, Hosts: []string{"*.atlassian.net"}})
	require.NoError(t, err)
	l, err = store.List(u, "HERO")
	require.NoError(t, err)
	assert.Equal(t, []string{"JIRA_TOKEN"}, find(l, "jira-sync").Secrets)
	assert.Equal(t, []string{"*.atlassian.net"}, find(l, "jira-sync").Hosts)

	l, err = store.List(u, "MOCK")
	require.NoError(t, err)
	assert.Equal(t, "img:private", find(l, "go").Image, "another project gets the private one")

	require.NoError(t, store.Delete(u, "HERO", "go"))
	l, err = store.List(u, "HERO")
	require.NoError(t, err)
	assert.Equal(t, "img:private", find(l, "go").Image)
}
