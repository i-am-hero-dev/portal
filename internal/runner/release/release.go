// Package release describes a released runner binary and checks that it is
// genuine. A release is the `iamhero` CLI built for each platform, uploaded
// next to a manifest (latest.json). The hub only passes the manifest on to
// runners; the runner trusts a binary only if its ed25519 signature checks
// out against the public key built into the runner. So neither a broken-in
// hub nor a swapped file in the bucket can make a runner run a binary that
// was not signed with the release key, which lives only in the owner's
// ansible vault.
package release

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"time"
)

// ManifestKey is where the newest release's manifest lives in the bucket.
const ManifestKey = "runner/latest.json"

// PublicKey is the release key's public half, base64. The private half is
// vault_runner_release_key in the ansible vault; `make runner-release`
// signs with it.
const PublicKey = "pxwlDOY0JhUUYOT3r422A1ZolyhUxEhJuh84D6/lwf4="

// Manifest is the newest release: one binary per platform.
type Manifest struct {
	// Version is the short commit the binaries were built from, the same
	// string a runner reports as its version.
	Version string `json:"version"`
	// CommitTime is when that commit was made. A runner updates only to a
	// release newer than its own commit, so a runner built locally from a
	// newer commit is never downgraded to the release.
	CommitTime time.Time `json:"commitTime"`
	// Files maps a platform ("darwin/arm64") to its binary.
	Files map[string]File `json:"files"`
	// PublishedAt is when the release was uploaded. The hub offers a release
	// only an hour after it, so several deploys in a row restart runners
	// once, on the last one. Not signed: it only delays a signed update.
	PublishedAt time.Time `json:"publishedAt"`
	// Urgent skips that hour (a fix runners need now).
	Urgent bool `json:"urgent,omitempty"`
	// Previous are the releases before this one, newest first, kept so that
	// a burst of deploys cannot starve runners: while the newest release is
	// still settling, the hub offers the newest older one that has settled.
	// Entries carry no history of their own (see WithHistory).
	Previous []Manifest `json:"previous,omitempty"`
}

// SettleTime is how long a release waits before runners are told about it.
const SettleTime = time.Hour

// maxHistory caps Previous when many releases are published inside one
// settle window.
const maxHistory = 10

// Settled reports whether runners may be offered this release at now: it is
// urgent, has no publish time (an older runner-release), or is SettleTime old.
func (m *Manifest) Settled(now time.Time) bool {
	return m.Urgent || m.PublishedAt.IsZero() || now.Sub(m.PublishedAt) >= SettleTime
}

// Offered returns the release to offer a runner on version at now: the
// newest of m and its Previous that has settled, or nil when there is none.
// It is m itself in the calm case (no deploy in the last hour). Walking from
// the newest down, reaching the runner's own version first means the runner
// is already on the newest settled release or ahead of it, so nothing is
// offered: a runner never goes back to an older release. A version that is
// not in the manifest is judged by the runner itself (by commit time).
func (m *Manifest) Offered(now time.Time, version string) *Manifest {
	candidates := append([]Manifest{*m}, m.Previous...)
	for i := range candidates {
		c := &candidates[i]
		if c.Version == version {
			return nil
		}
		if c.Settled(now) {
			return c
		}
	}
	return nil
}

// WithHistory sets m.Previous from the manifest it replaces (old, nil when
// there is none) as of now, the new release's publish time. It keeps every
// older release back to and including the newest one that has settled:
// anything older than that can never be offered again, anything newer may
// still be the one a runner gets while m settles. Past maxHistory entries
// the middle ones go, never the last: that is the oldest pending release
// (or the settled one), the first that runners can be offered.
func (m *Manifest) WithHistory(old *Manifest, now time.Time) {
	m.Previous = nil
	if old == nil {
		return
	}
	chain := append([]Manifest{*old}, old.Previous...)
	for i := range chain {
		chain[i].Previous = nil
		m.Previous = append(m.Previous, chain[i])
		if chain[i].Settled(now) {
			break
		}
	}
	if n := len(m.Previous); n > maxHistory {
		m.Previous = append(m.Previous[:maxHistory-1], m.Previous[n-1])
	}
}

// File is one binary of a release.
type File struct {
	// Key is the object key in the bucket.
	Key string `json:"key"`
	// SHA256 is the hex digest of the binary.
	SHA256 string `json:"sha256"`
	// Sig is the base64 ed25519 signature over Message(version, platform,
	// commit time, SHA256).
	Sig string `json:"sig"`
}

// Update is what the hub hands a runner that is behind: where to fetch the
// binary for its platform and how to check it.
type Update struct {
	Version    string    `json:"version"`
	CommitTime time.Time `json:"commitTime"`
	Platform   string    `json:"platform"`
	// URL is a short-lived download link.
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Sig    string `json:"sig"`
}

var (
	versionRe  = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
	platformRe = regexp.MustCompile(`^(darwin|linux)/(arm64|amd64)$`)
	shaRe      = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// ErrBadSignature: the binary was not signed with the release key.
var ErrBadSignature = errors.New("release signature does not match")

// Message is the exact bytes that are signed. Every field a runner acts on
// is in it, so none can be changed without breaking the signature: an old
// signed binary cannot be passed off as a newer version, nor a linux one as
// a darwin one.
func Message(version, platform string, commitTime time.Time, sha256hex string) []byte {
	return []byte("iamhero-runner-release\n" + version + "\n" + platform + "\n" +
		commitTime.UTC().Format(time.RFC3339) + "\n" + sha256hex + "\n")
}

// Sign signs one file of a release.
func Sign(key ed25519.PrivateKey, version, platform string, commitTime time.Time, sha256hex string) string {
	return base64.StdEncoding.EncodeToString(ed25519.Sign(key, Message(version, platform, commitTime, sha256hex)))
}

// Verify checks an update against pub (base64). The fields are validated
// first: they end up in file names and log lines.
func Verify(pub string, u *Update) error {
	if !versionRe.MatchString(u.Version) || !platformRe.MatchString(u.Platform) || !shaRe.MatchString(u.SHA256) {
		return fmt.Errorf("%w: malformed update", ErrBadSignature)
	}
	key, err := base64.StdEncoding.DecodeString(pub)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return fmt.Errorf("release public key: invalid")
	}
	sig, err := base64.StdEncoding.DecodeString(u.Sig)
	if err != nil {
		return ErrBadSignature
	}
	if !ed25519.Verify(ed25519.PublicKey(key), Message(u.Version, u.Platform, u.CommitTime, u.SHA256), sig) {
		return ErrBadSignature
	}
	return nil
}

// ValidPlatform reports whether p is a platform releases are built for.
func ValidPlatform(p string) bool { return platformRe.MatchString(p) }
