// Command runner-release publishes runner binaries for self-update: it
// signs each binary with the release key, uploads it to the R2 bucket and
// then writes runner/latest.json, which the hub reads to tell runners about
// the new version. `make runner-release` builds the binaries and runs it.
//
//	runner-release -version abc1234 -commit-time 2026-12-12T10:00:00Z \
//	  darwin/arm64=bin/release/iamhero-darwin-arm64 linux/amd64=bin/release/iamhero-linux-amd64
//
// Environment: R2_ENDPOINT, R2_BUCKET, R2_ACCESS_KEY_ID,
// R2_SECRET_ACCESS_KEY (the hub's attachment bucket) and
// RUNNER_RELEASE_KEY (base64 ed25519 seed from the ansible vault);
// RUNNER_RELEASE_SEEN, see seenVersions. Without
// R2 it does nothing and says so: the open-source build has no hosted
// binaries, its runners are built and installed by hand.
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/runner/release"
)

func main() {
	fs := flag.NewFlagSet("runner-release", flag.ExitOnError)
	version := fs.String("version", "", "short commit of the build")
	commitTime := fs.String("commit-time", "", "commit time, RFC3339")
	current := fs.Bool("current", false, "print the version of the newest published release that has the platform given as argument (empty if none, no-storage without R2) and exit")
	_ = fs.Parse(os.Args[1:]) //nolint:errcheck // ExitOnError exits on a bad flag
	run := func() error { return publishRelease(*version, *commitTime, fs.Args()) }
	if *current {
		run = func() error { return printCurrent(fs.Arg(0)) }
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "runner-release:", err)
		os.Exit(1)
	}
}

func publishRelease(version, commitTime string, binaries []string) error {
	if os.Getenv("R2_ENDPOINT") == "" || os.Getenv("R2_BUCKET") == "" {
		fmt.Println("runner-release: R2 is not configured, no runner release published")
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	m, err := newManifest(ctx, "", version, commitTime)
	if err != nil {
		return err
	}
	m.Urgent = os.Getenv("RUNNER_RELEASE_URGENT") == "1"
	key, err := releaseKey()
	if err != nil {
		return err
	}
	r2, err := attachment.NewR2(os.Getenv("R2_ENDPOINT"), os.Getenv("R2_BUCKET"), os.Getenv("R2_ACCESS_KEY_ID"), os.Getenv("R2_SECRET_ACCESS_KEY"))
	if err != nil {
		return err
	}
	if len(binaries) == 0 {
		return errors.New("no binaries given (platform=path)")
	}
	for _, arg := range binaries {
		platform, path, ok := strings.Cut(arg, "=")
		if !ok || !release.ValidPlatform(platform) {
			return fmt.Errorf("bad binary argument %q: want darwin/arm64=path", arg)
		}
		f, perr := publish(ctx, r2, key, m, platform, path)
		if perr != nil {
			return perr
		}
		m.Files[platform] = f
	}
	// The manifest goes last: runners only learn about a release once all
	// its binaries are in place.
	stored, err := putManifest(ctx, r2, m, seenVersions(os.Getenv("RUNNER_RELEASE_SEEN")), gitDescends(ctx, ""))
	if err != nil {
		return err
	}
	if m.Urgent && (stored == nil || len(stored.Files) < len(m.Files)) {
		fmt.Println("runner-release: URGENT=1 does not count for the platforms that this run did not publish")
	}
	if stored == nil {
		fmt.Printf("runner-release: %s was not published for %s: each platform has it already, or another build that it does not come after (see above)\n", m.Version, strings.Join(slices.Sorted(maps.Keys(m.Files)), ", "))
		return nil
	}
	for p := range m.Files {
		if _, ok := stored.Files[p]; !ok {
			fmt.Printf("runner-release: %s left out: another build that %s does not come after was published meanwhile\n", p, m.Version)
		}
	}
	when := "in an hour (URGENT=1 for now)"
	if m.Urgent {
		when = "now (urgent)"
	}
	fmt.Printf("runner-release: published %s for %d platforms; runners get it %s\n", stored.Version, len(stored.Files), when)
	return nil
}

// newManifest is the release of a commit before it has binaries. dir is the checkout that
// knows the commit, "" = the working directory.
func newManifest(ctx context.Context, dir, version, commitTime string) (*release.Manifest, error) {
	t, err := time.Parse(time.RFC3339, commitTime)
	if err != nil {
		return nil, fmt.Errorf("-commit-time: %w", err)
	}
	return &release.Manifest{Version: version, Commit: commitOf(ctx, dir, version), CommitTime: t.UTC(), Files: map[string]release.File{}}, nil
}

// printCurrent prints the newest version in runner/latest.json that has a binary for
// platform, or nothing when there is none yet: the script compares it with the commit
// to publish and skips a release when the runner's code did not change.
func printCurrent(platform string) error {
	if !release.ValidPlatform(platform) {
		return fmt.Errorf("-current %q: want a platform, darwin/arm64", platform)
	}
	if os.Getenv("R2_ENDPOINT") == "" || os.Getenv("R2_BUCKET") == "" {
		fmt.Println("no-storage")
		return nil
	}
	r2, err := attachment.NewR2(os.Getenv("R2_ENDPOINT"), os.Getenv("R2_BUCKET"), os.Getenv("R2_ACCESS_KEY_ID"), os.Getenv("R2_SECRET_ACCESS_KEY"))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	m, _, err := readManifest(ctx, r2)
	if err != nil || m == nil {
		return err
	}
	if m = m.For(platform); m != nil {
		fmt.Println(m.Version)
	}
	return nil
}

// publish signs and uploads one binary.
func publish(ctx context.Context, r2 *attachment.R2, key ed25519.PrivateKey, m *release.Manifest, platform, path string) (release.File, error) {
	data, err := os.ReadFile(path) //nolint:gosec // path is the make target's own build output
	if err != nil {
		return release.File{}, fmt.Errorf("read %s: %w", path, err)
	}
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	f := release.File{Key: fileKey(m.Version, platform, digest), SHA256: digest}
	f.Sig = release.Sign(key, m.Version, platform, m.CommitTime, f.SHA256)
	// Check against the key built into the runners, so a release signed with
	// the wrong key fails here and not on every machine.
	u := release.Update{Version: m.Version, Platform: platform, CommitTime: m.CommitTime, SHA256: f.SHA256, Sig: f.Sig}
	if err := release.Verify(release.PublicKey, &u); err != nil {
		return release.File{}, fmt.Errorf("RUNNER_RELEASE_KEY does not match release.PublicKey: %w", err)
	}
	if err := r2.Put(ctx, f.Key, "application/octet-stream", data); err != nil {
		return release.File{}, err
	}
	fmt.Printf("runner-release: %s %s (%d bytes)\n", platform, f.Key, len(data))
	return f, nil
}

// fileKey is where a binary lives. The digest is part of it: a macOS signature holds
// its time, so the same commit published twice gives two different files, and the first
// one is still offered from the history of the manifest.
func fileKey(version, platform, digest string) string {
	return "runner/" + version + "/" + digest[:16] + "/iamhero-" + strings.ReplaceAll(platform, "/", "-")
}

// releaseKey reads the signing key from the environment.
func releaseKey() (ed25519.PrivateKey, error) {
	seed, err := base64.StdEncoding.DecodeString(os.Getenv("RUNNER_RELEASE_KEY"))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("RUNNER_RELEASE_KEY must be a base64 ed25519 seed (vault_runner_release_key)")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}
