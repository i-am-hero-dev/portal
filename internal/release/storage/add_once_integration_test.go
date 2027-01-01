//go:build integration

package storage

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/faults"
	"iamhero.dev/pkg/tenant"
)

func keyed(project bson.ObjectID, sha, key, reason string) *model.Mark {
	return &model.Mark{ProjectID: project, Kind: model.KindHold, SHA: sha, Key: key, Reason: reason}
}

// ofKey are the stored marks of a key, of every project and tenant.
func ofKey(t *testing.T, s *Marks, key string) (out []model.Mark) {
	t.Helper()
	cur, err := s.coll.Find(t.Context(), bson.D{{Key: fieldKey, Value: key}})
	require.NoError(t, err)
	require.NoError(t, cur.All(t.Context(), &out))
	return out
}

func TestAddOnce_AtTheSameMoment(t *testing.T) {
	ctx, s, project := tenant.Set(t.Context(), "alice"), marks(t), bson.NewObjectID()
	type answer struct {
		m     *model.Mark
		added bool
	}
	answers := make(chan answer, 8)
	for _, err := range atOnce(func() error {
		m, added, err := s.AddOnce(ctx, keyed(project, "a", "f1", bson.NewObjectID().Hex()))
		answers <- answer{m, added}
		return err
	}) {
		require.NoError(t, err)
	}
	close(answers)
	stored := ofKey(t, s, "f1")
	require.Len(t, stored, 1)
	added := 0
	for a := range answers {
		assert.Equal(t, []any{stored[0].ID, stored[0].Reason}, []any{a.m.ID, a.m.Reason})
		if a.added {
			added++
		}
	}
	assert.Equal(t, 1, added)
}

func TestAddOnce_LostAnswer(t *testing.T) {
	ctx, s, project := tenant.Set(t.Context(), "alice"), marks(t), bson.NewObjectID()
	db := faults.NewMongo(t, dockermongo.SharedURI(t), s.coll.Database().Name())
	f := NewMarks(db.Session())
	db.LoseAnswer(s.coll.Name(), 1)
	_, _, err := f.AddOnce(ctx, keyed(project, "a", "f1", "first"))
	require.Error(t, err)
	stored := ofKey(t, s, "f1")
	require.Len(t, stored, 1, "it was written")
	for _, m := range []*model.Mark{keyed(project, "a", "f1", "first"), keyed(project, "b", "f1", "second")} {
		got, added, aerr := f.AddOnce(ctx, m)
		require.NoError(t, aerr)
		assert.False(t, added)
		assert.Equal(t, &stored[0], got)
	}
	assert.Equal(t, stored, ofKey(t, s, "f1"))
}

func TestAddOnce_FailedWrite(t *testing.T) {
	ctx, s, project := tenant.Set(t.Context(), "alice"), marks(t), bson.NewObjectID()
	db := faults.NewMongo(t, dockermongo.SharedURI(t), s.coll.Database().Name())
	f := NewMarks(db.Session())
	db.Fail(s.coll.Name(), 1)
	_, _, err := f.AddOnce(ctx, keyed(project, "a", "f1", "first"))
	require.ErrorIs(t, err, faults.ErrInjected)
	require.Empty(t, ofKey(t, s, "f1"))
	got, added, err := f.AddOnce(ctx, keyed(project, "a", "f1", "second"))
	require.NoError(t, err)
	assert.Equal(t, []any{true, "second"}, []any{added, got.Reason})
}

func TestAddOnce_ClearedStaysCleared(t *testing.T) {
	ctx, s, project := tenant.Set(t.Context(), "alice"), marks(t), bson.NewObjectID()
	first, _, err := s.AddOnce(ctx, keyed(project, "a", "f1", "why"))
	require.NoError(t, err)
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	_, err = s.Clear(ctx, project, first.ID, &actor.Actor{ID: "bob", Name: "Bob", Type: actor.TypeUser}, at, false)
	require.NoError(t, err)
	got, added, err := s.AddOnce(ctx, keyed(project, "a", "f1", "again"))
	require.NoError(t, err)
	assert.Equal(t, []any{false, first.ID, "why", "bob", "Bob"}, []any{added, got.ID, got.Reason, got.ClearedByID, got.ClearedByName})
	require.NotNil(t, got.ClearedAt)
	assert.True(t, at.Equal(*got.ClearedAt))
	open, err := s.Open(ctx, project, []string{"a"})
	require.NoError(t, err)
	assert.Empty(t, open)
}

func TestAddOnce_TwoKeysOnOneCommit(t *testing.T) {
	ctx, s, project := tenant.Set(t.Context(), "alice"), marks(t), bson.NewObjectID()
	one, _, err := s.AddOnce(ctx, keyed(project, "a", "f1", "one"))
	require.NoError(t, err)
	two, added, err := s.AddOnce(ctx, keyed(project, "a", "f12", "two"))
	require.NoError(t, err)
	assert.True(t, added)
	_, err = s.Clear(ctx, project, one.ID, &actor.Actor{ID: "bob"}, time.Now(), false)
	require.NoError(t, err)
	open, err := s.Open(ctx, project, []string{"a"})
	require.NoError(t, err)
	require.Len(t, open, 1)
	assert.Equal(t, two.ID, open[0].ID)
}

func TestAddOnce_KeysOfOneProject(t *testing.T) {
	alice, bob := tenant.Set(t.Context(), "alice"), tenant.Set(t.Context(), "bob")
	s, project := marks(t), bson.NewObjectID()
	for _, c := range []struct {
		ctx     context.Context
		project bson.ObjectID
	}{{alice, project}, {alice, bson.NewObjectID()}, {bob, project}} {
		_, added, err := s.AddOnce(c.ctx, keyed(c.project, "a", "f1", "why"))
		require.NoError(t, err)
		assert.True(t, added)
	}
	assert.Len(t, ofKey(t, s, "f1"), 3)
}

// Another unique index of the collection refuses the mark, and no mark has its key.
func TestAddOnce_AnotherDuplicateIsAnError(t *testing.T) {
	ctx, s, project := tenant.Set(t.Context(), "alice"), marks(t), bson.NewObjectID()
	_, err := s.coll.Indexes().CreateOne(ctx, mongo.IndexModel{Keys: bson.D{{Key: "reason", Value: 1}}, Options: options.Index().SetUnique(true)})
	require.NoError(t, err)
	_, _, err = s.AddOnce(ctx, keyed(project, "a", "f1", "same"))
	require.NoError(t, err)
	m, added, err := s.AddOnce(ctx, keyed(project, "a", "f2", "same"))
	require.True(t, mongo.IsDuplicateKeyError(err), "%v", err)
	assert.Nil(t, m)
	assert.False(t, added)
}

func TestAddOnce_MarksWithoutAKeyStay(t *testing.T) {
	ctx, s, project := tenant.Set(t.Context(), "alice"), marks(t), bson.NewObjectID()
	for range 2 {
		require.NoError(t, s.Add(ctx, keyed(project, "a", "", "by a person")))
	}
	back := &model.Mark{ProjectID: project, Kind: model.KindHold, SHA: "a", RollbackID: "r1"}
	again := *back
	require.NoError(t, s.Add(ctx, back))
	require.ErrorIs(t, s.Add(ctx, &again), release.ErrRollbackKnown)
	_, _, err := s.AddOnce(ctx, keyed(project, "a", "", "no key"))
	require.Error(t, err)
	open, err := s.Open(ctx, project, []string{"a"})
	require.NoError(t, err)
	assert.Len(t, open, 3)
}
