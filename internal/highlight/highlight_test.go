package highlight

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// testSession(t) is the package's database on the shared Mongo container; a
// test that calls it is skipped without Docker.
func testSession(t testing.TB) *mg.Session {
	t.Helper()
	return dockermongo.SharedSession(t, "test_highlight")
}

// TestMain removes the shared Mongo container if a test started one
// (HERO-291: Mongo starts on first use, so unit tests run without Docker).
func TestMain(m *testing.M) {
	code := m.Run()
	dockermongo.StopShared()
	os.Exit(code)
}

func ctxFor(tid string) context.Context {
	return actor.Set(tenant.Set(context.Background(), tid), actor.Actor{ID: "u1", Type: actor.TypeUser})
}

func TestService_AddListDelete(t *testing.T) {
	s := New(testSession(t))
	require.NoError(t, s.EnsureIndexes(context.Background()))
	ctx := ctxFor("t-hl")
	task := bson.NewObjectID()

	h, err := s.Add(ctx, task, Input{Target: TargetDescription, Exact: "key phrase", Prefix: strings.Repeat("p", 100), Suffix: "after"})
	require.NoError(t, err)
	assert.Equal(t, "you", h.By)
	assert.Len(t, []rune(h.Prefix), MaxContext, "prefix is cut to the last 64 runes")

	att := "attachment:" + bson.NewObjectID().Hex()
	_, err = s.Add(ctx, task, Input{Target: att, Exact: "<img src=x onerror=alert(1)>"})
	require.NoError(t, err, "stored as text; the page never parses it as HTML")

	list, err := s.List(ctx, task)
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, "key phrase", list[0].Exact)

	other, err := s.List(ctxFor("other-tenant"), task)
	require.NoError(t, err)
	assert.Empty(t, other, "tenant isolation")

	require.ErrorIs(t, s.Delete(ctx, bson.NewObjectID(), h.ID.Hex()), ErrNotFound, "wrong task cannot delete it")
	require.ErrorIs(t, s.Delete(ctxFor("other-tenant"), task, h.ID.Hex()), ErrNotFound)
	require.NoError(t, s.Delete(ctx, task, h.ID.Hex()))
	require.ErrorIs(t, s.Delete(ctx, task, h.ID.Hex()), ErrNotFound)
}

func TestService_Add_Validates(t *testing.T) {
	s := New(testSession(t))
	ctx := ctxFor("t-hl-v")
	task := bson.NewObjectID()
	for name, in := range map[string]Input{
		"bad target": {Target: "comment", Exact: "x"},
		"bad att id": {Target: "attachment:zz", Exact: "x"},
		"blank":      {Target: TargetDescription, Exact: "   "},
		"too long":   {Target: TargetDescription, Exact: strings.Repeat("a", MaxExact+1)},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := s.Add(ctx, task, in)
			require.Error(t, err)
		})
	}
}
