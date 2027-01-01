package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/wal"
	"iamhero.dev/internal/wal/model"
	"iamhero.dev/internal/wal/service"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// fakeStore keeps what was inserted and what the last query was.
type fakeStore struct {
	entries []model.Entry
	filter  wal.Filter
	taken   bool // every key is taken, and by the time it is read its entry is gone
}

var errGone = errors.New("no such entry")

func (f *fakeStore) ByKey(_ context.Context, _, key string) (*model.Entry, error) {
	for i := range f.entries {
		if f.entries[i].ImportKey == key {
			return &f.entries[i], nil
		}
	}
	return nil, errGone
}

func (f *fakeStore) Insert(ctx context.Context, e *model.Entry) (bool, error) {
	if f.taken {
		return false, nil
	}
	if _, err := f.ByKey(ctx, e.ProjectKey, e.ImportKey); e.ImportKey != "" && err == nil {
		return false, nil
	}
	f.entries = append(f.entries, *e)
	return true, nil
}

func (f *fakeStore) Find(_ context.Context, fl *wal.Filter) ([]model.Entry, error) {
	f.filter = *fl
	return f.entries, nil
}

func (f *fakeStore) Get(_ context.Context, _ string, id bson.ObjectID) (*model.Entry, error) {
	for i := range f.entries {
		if f.entries[i].ID == id {
			return &f.entries[i], nil
		}
	}
	return nil, errx.NotFound("wal entry not found")
}

// visible says only the listed projects exist for the caller.
type visible []string

func (v visible) Check(_ context.Context, key string) error {
	for _, k := range v {
		if k == key {
			return nil
		}
	}
	return errx.NotFound("project not found: " + key)
}

func newSvc(t *testing.T, store *fakeStore) *service.Service {
	t.Helper()
	at := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	s, err := service.New(service.Config{Storage: store, Projects: visible{"HERO"}, Clock: func() time.Time { return at }})
	require.NoError(t, err)
	return s
}

func TestAppend_StoresCleanedEntryWithServerTime(t *testing.T) {
	store := &fakeStore{}
	ctx := tenant.Set(context.Background(), "t1")
	e, err := newSvc(t, store).Append(ctx, &wal.AppendInput{
		ProjectKey: " hero ", Title: "  DEMO-1 done ", Kind: "result", Body: " body ",
		TaskKeys: []string{"hero-1", "HERO-1"}, Commits: []string{"ABCDEF1"}, Session: "s-1", Author: "alice",
	})
	require.NoError(t, err)
	assert.Equal(t, "HERO", e.ProjectKey)
	assert.Equal(t, model.KindResult, e.Kind)
	assert.Equal(t, "DEMO-1 done", e.Title)
	assert.Equal(t, "body", e.Body)
	assert.Equal(t, []string{"HERO-1"}, e.TaskKeys)
	assert.Equal(t, []string{"abcdef1"}, e.Commits)
	assert.Equal(t, "t1", e.TenantID)
	assert.Equal(t, 2026, e.CreatedAt.Year())
	require.Len(t, store.entries, 1)
}

func TestAppend_Refusals(t *testing.T) {
	long := make([]rune, model.MaxTitle+1)
	for i := range long {
		long[i] = 'x'
	}
	tests := []struct {
		name string
		in   wal.AppendInput
	}{
		{"no title", wal.AppendInput{ProjectKey: "HERO"}},
		{"two-line title", wal.AppendInput{ProjectKey: "HERO", Title: "a\nb"}},
		{"long title", wal.AppendInput{ProjectKey: "HERO", Title: string(long)}},
		{"bad kind", wal.AppendInput{ProjectKey: "HERO", Title: "t", Kind: "LOUD"}},
		{"bad task key", wal.AppendInput{ProjectKey: "HERO", Title: "t", TaskKeys: []string{"nope"}}},
		{"bad sha", wal.AppendInput{ProjectKey: "HERO", Title: "t", Commits: []string{"xyz"}}},
		{"bad session", wal.AppendInput{ProjectKey: "HERO", Title: "t", Session: "a b"}},
		{"bad project key", wal.AppendInput{ProjectKey: "x y", Title: "t"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeStore{}
			_, err := newSvc(t, store).Append(tenant.Set(context.Background(), "t1"), &tc.in)
			require.Error(t, err)
			assert.Empty(t, store.entries, "nothing is written on a refusal")
		})
	}
}

func TestAppend_InvisibleProjectIsNotFoundAndWritesNothing(t *testing.T) {
	store := &fakeStore{}
	_, err := newSvc(t, store).Append(tenant.Set(context.Background(), "t1"), &wal.AppendInput{ProjectKey: "ACME", Title: "t"})
	require.Error(t, err)
	assert.Empty(t, store.entries)
}

func TestRead_BuildsFilterAndPages(t *testing.T) {
	store := &fakeStore{}
	ctx := tenant.Set(context.Background(), "t1")
	s := newSvc(t, store)
	first, err := s.Append(ctx, &wal.AppendInput{ProjectKey: "HERO", Title: "one"})
	require.NoError(t, err)

	_, err = s.Read(ctx, &wal.ReadInput{ProjectKey: "hero", TaskKey: "hero-3", Kind: "decision", Query: " x ", Limit: 500, Before: first.ID.Hex()})
	require.NoError(t, err)
	f := store.filter
	assert.Equal(t, "HERO", f.ProjectKey)
	assert.Equal(t, "HERO-3", f.TaskKey)
	assert.Equal(t, model.KindDecision, f.Kind)
	assert.Equal(t, "x", f.Query)
	assert.Equal(t, wal.MaxLimit, f.Limit)
	assert.Equal(t, first.ID, f.BeforeID)
	assert.Equal(t, first.CreatedAt, f.BeforeAt)

	_, err = s.Read(ctx, &wal.ReadInput{ProjectKey: "HERO"})
	require.NoError(t, err)
	assert.Equal(t, wal.DefaultLimit, store.filter.Limit)
}

func TestRead_Refusals(t *testing.T) {
	s := newSvc(t, &fakeStore{})
	ctx := tenant.Set(context.Background(), "t1")
	for name, in := range map[string]wal.ReadInput{
		"other project":  {ProjectKey: "ACME"},
		"bad kind":       {ProjectKey: "HERO", Kind: "x"},
		"bad task key":   {ProjectKey: "HERO", TaskKey: "1"},
		"bad before":     {ProjectKey: "HERO", Before: "zz"},
		"unknown before": {ProjectKey: "HERO", Before: bson.NewObjectID().Hex()},
	} {
		_, err := s.Read(ctx, &in)
		assert.Error(t, err, name)
	}
}
