package areascope_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/areascope"
)

func TestFilters_NoScopeLeavesFilterAlone(t *testing.T) {
	f := bson.D{{Key: "tenantID", Value: "t"}}
	assert.Equal(t, f, areascope.TaskFilter(context.Background(), f))
	assert.Equal(t, f, areascope.ProjectFilter(context.Background(), f))
	assert.True(t, areascope.AllowsArea(context.Background(), ""))
}

func TestFilters_ScopeAddsAndCondition(t *testing.T) {
	id := bson.NewObjectID()
	ctx := areascope.With(context.Background(), &areascope.Scope{Areas: []string{"Work"}, ProjectIDs: []bson.ObjectID{id}})
	f := bson.D{{Key: "projectID", Value: id}}

	got := areascope.TaskFilter(ctx, f)
	assert.Equal(t, bson.D{
		{Key: "projectID", Value: id},
		{Key: "$and", Value: bson.A{bson.D{{Key: "projectID", Value: bson.D{{Key: "$in", Value: []bson.ObjectID{id}}}}}}},
	}, got)
	assert.Len(t, f, 1, "caller's filter is not mutated")

	got = areascope.ProjectFilter(ctx, bson.D{})
	assert.Equal(t, bson.D{{Key: "$and", Value: bson.A{bson.D{{Key: "area", Value: bson.D{{Key: "$in", Value: bson.A{
		bson.Regex{Pattern: "^Work$", Options: "i"},
	}}}}}}}}, got)

	assert.True(t, areascope.AllowsArea(ctx, "Work"))
	assert.False(t, areascope.AllowsArea(ctx, "Home"))
	assert.False(t, areascope.AllowsArea(ctx, ""), "no-area projects are outside every scope")
}

func TestTaskFilter_EmptyScopeMatchesNothing(t *testing.T) {
	ctx := areascope.With(context.Background(), &areascope.Scope{Areas: []string{"Empty"}})
	got := areascope.TaskFilter(ctx, bson.D{})
	assert.Equal(t, bson.D{{Key: "$and", Value: bson.A{bson.D{{Key: "projectID", Value: bson.D{{Key: "$in", Value: []bson.ObjectID{}}}}}}}}, got)
}

func TestCheckVia_OnlyForLimitedRequests(t *testing.T) {
	called := 0
	lookup := func() error { called++; return assert.AnError }
	assert.NoError(t, areascope.CheckVia(context.Background(), lookup))
	assert.Equal(t, 0, called, "unlimited request skips the lookup")
	limited := areascope.With(context.Background(), &areascope.Scope{Areas: []string{"Work"}})
	assert.ErrorIs(t, areascope.CheckVia(limited, lookup), assert.AnError)
	assert.Equal(t, 1, called)
}

func TestAllowsArea_IgnoresCase(t *testing.T) {
	ctx := areascope.With(context.Background(), &areascope.Scope{Areas: []string{"Work"}})
	assert.True(t, areascope.AllowsArea(ctx, "work"))
	assert.True(t, areascope.AllowsArea(ctx, " WORK "))
	assert.False(t, areascope.AllowsArea(ctx, "Workshop"), "same letters is not enough, the whole name must match")
}

func TestProjectFilter_QuotesTheName(t *testing.T) {
	ctx := areascope.With(context.Background(), &areascope.Scope{Areas: []string{"a.b"}})
	got := areascope.ProjectFilter(ctx, bson.D{})
	in := got[0].Value.(bson.A)[0].(bson.D)[0].Value.(bson.D)[0].Value.(bson.A)
	assert.Equal(t, bson.Regex{Pattern: `^a\.b$`, Options: "i"}, in[0], "a dot in a name must not match any character")
}

func TestCanonical_ReusesExistingSpelling(t *testing.T) {
	known := []string{"Acme", "SOFTHOBBY"}
	assert.Equal(t, "SOFTHOBBY", areascope.Canonical(" softhobby ", known))
	assert.Equal(t, "Acme", areascope.Canonical("acme", known))
	assert.Equal(t, "Garden", areascope.Canonical(" Garden ", known), "no match keeps the given spelling, trimmed")
	assert.Empty(t, areascope.Canonical("  ", known))
}

func TestNoteOutsideFocus(t *testing.T) {
	ctx := areascope.WithFocus(context.Background(), "softhobby")
	assert.Empty(t, areascope.OutsideFocus(areascope.NoteOutsideFocus(ctx, "HERO", "SOFTHOBBY")), "inside the focus (case-insensitive)")
	assert.Equal(t, "PADAWAN", areascope.OutsideFocus(areascope.NoteOutsideFocus(ctx, "PADAWAN", "acme")))
	assert.Empty(t, areascope.OutsideFocus(areascope.NoteOutsideFocus(context.Background(), "X", "Y")), "no focus, nothing to note")
}
