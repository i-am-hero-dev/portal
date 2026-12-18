package release

import (
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func testUpdate(t *testing.T) (pub string, u Update, key ed25519.PrivateKey) {
	t.Helper()
	pk, key, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	u = Update{
		Version: "abc1234", Platform: "darwin/arm64",
		CommitTime: time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC),
		SHA256:     "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	}
	u.Sig = Sign(key, u.Version, u.Platform, u.CommitTime, u.SHA256)
	return base64.StdEncoding.EncodeToString(pk), u, key
}

// A signed update checks out; changing any signed field breaks it.
func TestVerify(t *testing.T) {
	pub, u, _ := testUpdate(t)
	require.NoError(t, Verify(pub, &u))

	for name, change := range map[string]func(*Update){
		"version":  func(x *Update) { x.Version = "abc1235" },
		"platform": func(x *Update) { x.Platform = "linux/amd64" },
		"time":     func(x *Update) { x.CommitTime = x.CommitTime.Add(time.Second) },
		"sha":      func(x *Update) { x.SHA256 = "1" + x.SHA256[1:] },
		"sig":      func(x *Update) { x.Sig = "AAAA" },
	} {
		x := u
		change(&x)
		require.ErrorIs(t, Verify(pub, &x), ErrBadSignature, name)
	}

	// Signed with another key.
	otherPub, _, _ := testUpdate(t)
	require.ErrorIs(t, Verify(otherPub, &u), ErrBadSignature)
}

// Malformed fields are refused before the signature is looked at.
func TestVerify_Malformed(t *testing.T) {
	pub, u, key := testUpdate(t)
	for _, bad := range []Update{
		{Version: "../x", Platform: u.Platform, SHA256: u.SHA256},
		{Version: u.Version, Platform: "windows/amd64", SHA256: u.SHA256},
		{Version: u.Version, Platform: u.Platform, SHA256: "xyz"},
	} {
		bad.Sig = Sign(key, bad.Version, bad.Platform, bad.CommitTime, bad.SHA256)
		require.ErrorIs(t, Verify(pub, &bad), ErrBadSignature)
	}
}

// The key built into the code is a valid ed25519 public key.
func TestPublicKey_IsValid(t *testing.T) {
	k, err := base64.StdEncoding.DecodeString(PublicKey)
	require.NoError(t, err)
	require.Len(t, k, ed25519.PublicKeySize)
}

// WithHistory keeps older releases back to the newest settled one and drops
// the rest; a release's own history is not nested.
func TestManifest_WithHistory(t *testing.T) {
	t0 := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	a := Manifest{Version: "aaaaaaa", PublishedAt: t0}
	b := Manifest{Version: "bbbbbbb", PublishedAt: t0.Add(40 * time.Minute)}
	b.WithHistory(&a, b.PublishedAt)
	require.Len(t, b.Previous, 1)

	c := Manifest{Version: "ccccccc", PublishedAt: t0.Add(80 * time.Minute)}
	c.WithHistory(&b, c.PublishedAt) // A is settled at 01:20, so A stays and nothing older matters
	require.Equal(t, []string{"bbbbbbb", "aaaaaaa"}, versions(c.Previous))
	require.Empty(t, c.Previous[0].Previous, "no nested history")

	d := Manifest{Version: "ddddddd", PublishedAt: t0.Add(2 * time.Hour)}
	d.WithHistory(&c, d.PublishedAt) // B (01:20 ago 80m) settled: A is dropped
	require.Equal(t, []string{"ccccccc", "bbbbbbb"}, versions(d.Previous))

	var none Manifest
	none.WithHistory(nil, t0)
	require.Empty(t, none.Previous)
}

func versions(ms []Manifest) []string {
	v := make([]string, 0, len(ms))
	for _, m := range ms {
		v = append(v, m.Version)
	}
	return v
}

// Many publishes inside one settle window: the cap drops middle entries but
// keeps the oldest pending release, the first one to settle.
func TestManifest_WithHistoryCapKeepsTheOldestPending(t *testing.T) {
	t0 := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	cur := Manifest{Version: "0000000", PublishedAt: t0}
	for i := 1; i <= maxHistory+5; i++ {
		next := Manifest{Version: fmt.Sprintf("%07d", i), PublishedAt: t0.Add(time.Duration(i) * time.Minute)}
		next.WithHistory(&cur, next.PublishedAt)
		cur = next
	}
	require.LessOrEqual(t, len(cur.Previous), maxHistory)
	require.Equal(t, "0000000", cur.Previous[len(cur.Previous)-1].Version)
	// An hour after the first publish it is the one offered.
	got := cur.Offered(t0.Add(61*time.Minute), "ffffff0")
	require.NotNil(t, got)
	require.Equal(t, "0000000", got.Version)
}

// A runner already on a release is never offered an older one.
func TestManifest_OfferedNeverGoesBack(t *testing.T) {
	t0 := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	a := Manifest{Version: "aaaaaaa", PublishedAt: t0}
	b := Manifest{Version: "bbbbbbb", PublishedAt: t0.Add(40 * time.Minute)}
	b.WithHistory(&a, b.PublishedAt)
	now := t0.Add(65 * time.Minute)
	require.Nil(t, b.Offered(now, "bbbbbbb"), "runner on the unsettled newest")
	require.Nil(t, b.Offered(now, "aaaaaaa"), "runner on the settled one")
	require.Equal(t, "aaaaaaa", b.Offered(now, "0000000").Version)
}
