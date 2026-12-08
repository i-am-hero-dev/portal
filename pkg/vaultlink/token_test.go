package vaultlink

import (
	"crypto/ed25519"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

func newKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	return pub, priv
}

func claims(now time.Time) Claims {
	return Claims{Aud: "v1", Kid: "k1", Path: "projects/план.md", Exp: now.Add(TTL).Unix(), JTI: "j1", Task: "HERO-1", User: "u1"}
}

func TestVerify(t *testing.T) {
	now := utc.Now()
	pub, priv := newKey(t)
	otherPub, otherPriv := newKey(t)
	keys := map[string]ed25519.PublicKey{"k1": pub}
	tok, err := Sign(claims(now), priv)
	require.NoError(t, err)

	got, err := Verify(tok, keys, "v1", now)
	require.NoError(t, err)
	assert.Equal(t, claims(now), got, "claims round-trip")

	forged, err := Sign(claims(now), otherPriv)
	require.NoError(t, err)
	body, sig, _ := strings.Cut(tok, ".")
	_, otherSig, _ := strings.Cut(forged, ".")

	cases := []struct {
		name string
		tok  string
		keys map[string]ed25519.PublicKey
		aud  string
		now  time.Time
		want error
	}{
		{"another key", forged, keys, "v1", now, ErrSignature},
		{"unknown kid", tok, map[string]ed25519.PublicKey{"k2": pub}, "v1", now, ErrUnknownKey},
		{"other vault", tok, keys, "v2", now, ErrAudience},
		{"expired", tok, keys, "v1", now.Add(TTL), ErrExpired},
		{"swapped signature", body + "." + otherSig, keys, "v1", now, ErrSignature},
		{"no dot", body + sig, keys, "v1", now, ErrMalformed},
		{"garbage", "a.b", keys, "v1", now, ErrMalformed},
		{"rotated key still verifies", tok, map[string]ed25519.PublicKey{"k0": otherPub, "k1": pub}, "v1", now, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Verify(c.tok, c.keys, c.aud, c.now)
			assert.ErrorIs(t, err, c.want)
		})
	}
}

func TestSign_RejectsBadPathAndMissingClaims(t *testing.T) {
	_, priv := newKey(t)
	c := claims(utc.Now())
	c.Path = "../etc/passwd"
	_, err := Sign(c, priv)
	require.ErrorIs(t, err, ErrBadPath)
	c = claims(utc.Now())
	c.Aud = ""
	_, err = Sign(c, priv)
	require.Error(t, err)
}

func TestCleanPath(t *testing.T) {
	bad := []string{
		"", "../x", "/etc/passwd", "a/../../b", "./a", "a//b", "a/", ".env", "notes/.env.local",
		".stversions/a.md", "x/.git/config", ".stfolder", "a/.envy", ".GIT/config", "a/.ENV", "a/.Env.local", "a/.ENVRC", ".git./x", "a/.git /x", "x/.STVERSIONS/a", "a/...", "a\\..\\b", "a\x00b", string([]byte{0xff}),
	}
	for _, p := range bad {
		_, err := CleanPath(p)
		assert.ErrorIs(t, err, ErrBadPath, p)
	}
	ok := []string{"a.md", "projects/my note.md", "проєкти/план.md", ".obsidian/app.json", "env.md"}
	for _, p := range ok {
		got, err := CleanPath(p)
		require.NoError(t, err, p)
		assert.Equal(t, p, got)
	}
}

func TestParseRef(t *testing.T) {
	name, p, err := ParseRef(" VAULT:notes/проєкти/my note.md ")
	require.NoError(t, err)
	assert.Equal(t, "notes", name)
	assert.Equal(t, "проєкти/my note.md", p)
	for _, bad := range []string{"notes/a.md", "vault:notes", "vault:/a.md", "vault:big comp/a.md", "vault:x/../a", "vault:x/.env", "vault:x//a"} {
		_, _, err := ParseRef(bad)
		assert.Error(t, err, bad)
	}
}

func TestOutdated(t *testing.T) {
	assert.False(t, Outdated(ProxyVersion("abc123")))
	assert.True(t, Outdated("398cc9f"), "pre-release builds report only a commit")
	assert.True(t, Outdated("0.0.9+abc"))
}
