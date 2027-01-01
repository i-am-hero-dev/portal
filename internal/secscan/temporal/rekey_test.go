package temporal

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/pkg/logmask"
	"iamhero.dev/pkg/tenant"
)

var bob = mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == "bob" })

func bsonID() bson.ObjectID { return bson.NewObjectID() }

// current matches a key that is sealed by the current encryption key.
func (r *rig) current() any {
	return mock.MatchedBy(func(v string) bool { return !r.scans.Keys.NeedsRewrite(v) })
}

// pathIDs are those of the findings that were written.
func (r *rig) pathIDs() []string {
	r.t.Helper()
	var out []string
	for _, f := range r.findings() {
		out = append(out, f.PathID)
	}
	return out
}

// reseal runs ResealKeys on a scan that has this key, and expects a write when write is set.
func (r *rig) reseal(s *model.Scan, write bool) string {
	r.t.Helper()
	r.step(nil)
	r.store.EXPECT().WithIDKey(mock.Anything).Return([]model.Scan{*s}, nil).Once()
	if write {
		r.store.EXPECT().SetIDKey(alice, r.id, s.IDKey, r.current()).Return(nil).Once()
	}
	require.NoError(r.t, r.scans.ResealKeys(context.Background()))
	if !write {
		return s.IDKey
	}
	all := calls(r.store.Calls, "SetIDKey")
	require.Len(r.t, all, 1)
	return all[0].String(3)
}

// A scan stores its findings and cannot move the checkpoint. The encryption key changes
// before the same commits are read again.
func TestScan_ANewEncryptionKey(t *testing.T) {
	r := newRig(t)
	r.push(shop, "b", starts)
	r.lists(shop, "a", "b", "b")
	c := r.git.commits[sha("b")]
	c.Files = append(c.Files, c.Files[0], c.Files[0])
	c.Files[1].Path = "backup/" + logmask.ShapeSamples()[3] + ".go"
	c.Files[2].Path = "backup/" + logmask.ShapeSamples()[3] + "x.go"
	stuck := func() {
		r.step(r.on("a", "x"))
		r.takesFindings()
		r.store.EXPECT().Move(alice, r.id, 0, shop, sha("a"), sha("b")).Return(errNotDone).Times(attempts)
		r.ends()
		r.scan()
	}
	stuck()
	first := r.pathIDs()
	require.Len(t, first, 3)

	r.scans.Keys = keyring(t, "two", "one")
	stuck()
	assert.Equal(t, first, r.pathIDs(), "the key before is still known")

	off := r.on("a", "x")
	off.EveryDays, off.Offs = 0, 1
	resealed := r.reseal(off, true) // also of a scan that is off
	assert.NotEqual(t, r.key, resealed)
	off.IDKey = resealed
	r.reseal(off, false) // nothing to do

	r.scans.Keys, r.key = keyring(t, "two"), resealed
	r.reading("a", "b", "b")
	assert.Equal(t, first, r.pathIDs(), "the key before is dropped")
}

func TestScan_AKeyThatDoesNotOpenIsNotReplaced(t *testing.T) {
	r := newRig(t)
	r.push(shop, "b", starts)
	r.push(shop, "c", starts)
	r.lists(shop, "b", "c", "c")
	before := r.on("b", "x")
	r.scans.Keys = keyring(t, "four")
	r.step(nil)
	r.store.EXPECT().WithIDKey(mock.Anything).Return([]model.Scan{*before}, nil).Once()
	require.Error(t, r.scans.ResealKeys(r.ctx))

	r.step(before)
	r.ends() // and no new key, no finding, no move
	res := r.scan()
	require.Len(t, res.Problems, 1)
	assert.Contains(t, res.Problems[0].Why, "encryption key of the server")
	assert.False(t, r.passable(before, 0))
	assert.Less(t, r.took, time.Minute, "trying again does not help")
	assert.Empty(t, r.findings())
}
