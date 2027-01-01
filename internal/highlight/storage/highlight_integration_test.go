//go:build integration

package storage_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/highlight"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

func ctxFor(tid string) context.Context {
	return actor.Set(tenant.Set(context.Background(), tid), actor.Actor{ID: "u1", Type: actor.TypeUser})
}

func TestService_AddListDelete(t *testing.T) {
	s := highlight.New(dockermongo.PackageDatabase(t))
	require.NoError(t, s.EnsureIndexes(context.Background()))
	ctx, other := ctxFor(bson.NewObjectID().Hex()), ctxFor(bson.NewObjectID().Hex())
	task := bson.NewObjectID()

	h, err := s.Add(ctx, task, highlight.Input{Target: highlight.TargetDescription, Exact: "key phrase", Prefix: strings.Repeat("p", 100), Suffix: "after"})
	require.NoError(t, err)
	assert.Equal(t, "you", h.By)
	assert.Len(t, []rune(h.Prefix), highlight.MaxContext, "prefix is cut to the last 64 runes")

	att := "attachment:" + bson.NewObjectID().Hex()
	_, err = s.Add(ctx, task, highlight.Input{Target: att, Exact: "<img src=x onerror=alert(1)>"})
	require.NoError(t, err, "stored as text; the page never parses it as HTML")

	list, err := s.List(ctx, task)
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, "key phrase", list[0].Exact)

	hidden, err := s.List(other, task)
	require.NoError(t, err)
	assert.Empty(t, hidden, "tenant isolation")

	require.ErrorIs(t, s.Delete(ctx, bson.NewObjectID(), h.ID.Hex()), highlight.ErrNotFound, "wrong task cannot delete it")
	require.ErrorIs(t, s.Delete(other, task, h.ID.Hex()), highlight.ErrNotFound)
	require.NoError(t, s.Delete(ctx, task, h.ID.Hex()))
	require.ErrorIs(t, s.Delete(ctx, task, h.ID.Hex()), highlight.ErrNotFound)
}
