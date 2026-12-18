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
// RUNNER_RELEASE_KEY (base64 ed25519 seed from the ansible vault). Without
// R2 it does nothing and says so: the open-source build has no hosted
// binaries, its runners are built and installed by hand.
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/runner/release"
)

func main() {
	fs := flag.NewFlagSet("runner-release", flag.ExitOnError)
	version := fs.String("version", "", "short commit of the build")
	commitTime := fs.String("commit-time", "", "commit time, RFC3339")
	current := fs.Bool("current", false, "print the version of the published release (empty if none) and exit")
	_ = fs.Parse(os.Args[1:]) //nolint:errcheck // ExitOnError exits on a bad flag
	run := func() error { return publishRelease(*version, *commitTime, fs.Args()) }
	if *current {
		run = printCurrent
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
	m := release.Manifest{Version: version, Files: map[string]release.File{}, Urgent: os.Getenv("RUNNER_RELEASE_URGENT") == "1"}
	t, err := time.Parse(time.RFC3339, commitTime)
	if err != nil {
		return fmt.Errorf("-commit-time: %w", err)
	}
	m.CommitTime = t.UTC()
	key, err := releaseKey()
	if err != nil {
		return err
	}
	r2, err := attachment.NewR2(os.Getenv("R2_ENDPOINT"), os.Getenv("R2_BUCKET"), os.Getenv("R2_ACCESS_KEY_ID"), os.Getenv("R2_SECRET_ACCESS_KEY"))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if len(binaries) == 0 {
		return errors.New("no binaries given (platform=path)")
	}
	for _, arg := range binaries {
		platform, path, ok := strings.Cut(arg, "=")
		if !ok || !release.ValidPlatform(platform) {
			return fmt.Errorf("bad binary argument %q: want darwin/arm64=path", arg)
		}
		f, perr := publish(ctx, r2, key, &m, platform, path)
		if perr != nil {
			return perr
		}
		m.Files[platform] = f
	}
	m.PublishedAt = time.Now().UTC()
	// Keep the release being replaced, so runners still get a settled one
	// while this one settles.
	prev, err := readManifest(ctx, r2)
	if err != nil {
		return err
	}
	m.WithHistory(prev, m.PublishedAt)
	// The manifest goes last: runners only learn about a release once all
	// its binaries are in place.
	body, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := r2.Put(ctx, release.ManifestKey, "application/json", body); err != nil {
		return err
	}
	when := "in an hour (URGENT=1 for now)"
	if m.Urgent {
		when = "now (urgent)"
	}
	fmt.Printf("runner-release: published %s for %d platforms; runners get it %s\n", m.Version, len(m.Files), when)
	return nil
}

// printCurrent prints the version in runner/latest.json, or nothing when
// there is no release yet: the script compares it with HEAD and skips a
// release when the runner's code did not change.
func printCurrent() error {
	if os.Getenv("R2_ENDPOINT") == "" || os.Getenv("R2_BUCKET") == "" {
		return nil
	}
	r2, err := attachment.NewR2(os.Getenv("R2_ENDPOINT"), os.Getenv("R2_BUCKET"), os.Getenv("R2_ACCESS_KEY_ID"), os.Getenv("R2_SECRET_ACCESS_KEY"))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	m, err := readManifest(ctx, r2)
	if err != nil || m == nil {
		return err
	}
	fmt.Println(m.Version)
	return nil
}

// publish signs and uploads one binary.
func publish(ctx context.Context, r2 *attachment.R2, key ed25519.PrivateKey, m *release.Manifest, platform, path string) (release.File, error) {
	data, err := os.ReadFile(path) //nolint:gosec // path is the make target's own build output
	if err != nil {
		return release.File{}, fmt.Errorf("read %s: %w", path, err)
	}
	sum := sha256.Sum256(data)
	f := release.File{
		Key:    "runner/" + m.Version + "/iamhero-" + strings.ReplaceAll(platform, "/", "-"),
		SHA256: hex.EncodeToString(sum[:]),
	}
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

// releaseKey reads the signing key from the environment.
func releaseKey() (ed25519.PrivateKey, error) {
	seed, err := base64.StdEncoding.DecodeString(os.Getenv("RUNNER_RELEASE_KEY"))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("RUNNER_RELEASE_KEY must be a base64 ed25519 seed (vault_runner_release_key)")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// readManifest reads the published manifest; nil with no error when there is
// none yet.
func readManifest(ctx context.Context, r2 *attachment.R2) (*release.Manifest, error) {
	data, err := r2.Get(ctx, release.ManifestKey)
	if err != nil {
		if strings.Contains(err.Error(), "does not exist") {
			return nil, nil
		}
		return nil, err
	}
	var m release.Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("manifest: %w", err)
	}
	return &m, nil
}
