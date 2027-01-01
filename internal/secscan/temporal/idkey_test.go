package temporal

import (
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/pkg/crypto"
)

func encryptionKey(id string) []byte { return []byte(strings.Repeat(id[:1], 32)) }

// keyring has a current key and those before it.
func keyring(t *testing.T, id string, before ...string) *crypto.Keyring {
	t.Helper()
	old := map[string][]byte{}
	for _, o := range before {
		old[o] = encryptionKey(o)
	}
	k, err := crypto.NewKeyring(id, encryptionKey(id), old)
	require.NoError(t, err)
	return k
}

// Two reads both find no key. Each offers its own, the store takes one, and both use
// what is stored then: TestMongo_TheKeyIsReplacedOnlyFromWhatWasRead.
func TestScan_TwoMakeTheKey(t *testing.T) {
	r := newRig(t)
	r.push(shop, "b", starts)
	r.step(nil)
	none := r.on("a", "x")
	none.IDKey = ""
	var both sync.WaitGroup
	both.Add(2)
	// Neither gets its answer before both have asked.
	r.store.EXPECT().Get(alice, r.id).Return(none, nil).Twice().Run(func(mock.Arguments) { both.Done(); both.Wait() })
	r.store.EXPECT().Get(alice, r.id).Return(r.on("a", "x"), nil).Twice()
	own := mock.MatchedBy(func(v string) bool { _, err := r.scans.Keys.Open(v, "secscan.id_key", r.id.Hex()); return err == nil })
	r.store.EXPECT().SetIDKey(alice, r.id, "", own).Return(nil).Once()
	r.store.EXPECT().SetIDKey(alice, r.id, "", own).Return(secscan.ErrMoved).Once()
	r.takesFindings()

	b := &secscan.Batch{Repo: shop, SHAs: []string{sha("b")}}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		scanner := *r.scans
		wg.Go(func() { _, errs[i] = scanner.Read(r.ctx, r.input(), r.id, b, false) })
	}
	wg.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	all := r.findings()
	require.Len(t, all, 2)
	assert.Equal(t, all[0].PathID, all[1].PathID, "one finding for the store")
}

// The waiter seals the keys of all tenants again, without a tenant of its own. The first
// one is sealed by another key that has the id of the current one.
func TestResealKeys_OfAllTenants(t *testing.T) {
	r := newRig(t)
	other, err := crypto.NewKeyring("two", encryptionKey("x"), nil)
	require.NoError(t, err)
	broken, err := other.Seal("secret", "secscan.id_key", r.id.Hex())
	require.NoError(t, err)
	mine, bobs := r.on("a", "x"), r.on("a", "x")
	mine.IDKey = broken
	bobs.TenantID, bobs.ProjectID = "bob", bsonID()
	bobs.IDKey = sealed(t, "one", bobs.ProjectID)

	r.scans.Keys = keyring(t, "two", "one")
	r.step(nil)
	r.store.EXPECT().WithIDKey(mock.Anything).Return([]model.Scan{*mine, *bobs}, nil).Once()
	// Only bob's is written: the one that fails does not stop it and is not replaced.
	r.store.EXPECT().SetIDKey(bob, bobs.ProjectID, bobs.IDKey, r.current()).Return(nil).Once()
	require.ErrorContains(t, r.scans.ResealKeys(t.Context()), r.id.Hex())
}
