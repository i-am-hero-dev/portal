package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/runner/release"
	"iamhero.dev/pkg/utc"
)

// maxTries is how often the manifest is merged again when others write it too.
const maxTries = 10

// putManifest publishes m: it merges it into the stored manifest and writes that only
// while nobody else did since it was read. A deploy and a Mac can publish at the same
// time. It returns what it stored, nil when all of m was there already.
func putManifest(ctx context.Context, r2 *attachment.R2, m *release.Manifest, seen map[string]string, descends release.Descends) (*release.Manifest, error) {
	var tried *release.Manifest
	for range maxTries {
		old, tag, err := readManifest(ctx, r2)
		if err != nil {
			return nil, err
		}
		if tried != nil && old != nil && old.WriteID == tried.WriteID {
			return tried, nil // the last write worked, only its answer was lost
		}
		merged := m.Merge(old, seen, utc.Now(), descends)
		if merged == nil {
			return nil, nil //nolint:nilnil // nothing to store is an answer
		}
		if merged.WriteID, err = writeID(); err != nil {
			return nil, err
		}
		body, err := json.MarshalIndent(merged, "", "  ")
		if err != nil {
			return nil, err
		}
		err = r2.PutIf(ctx, release.ManifestKey, "application/json", body, tag)
		if err == nil {
			return merged, nil
		}
		tried = merged
		if !errors.Is(err, attachment.ErrChanged) {
			return nil, err
		}
	}
	return nil, fmt.Errorf("%s: %w at each of %d tries", release.ManifestKey, attachment.ErrChanged, maxTries)
}

// writeID is a random id of one write; the version and the time can be the same for two
// writers of one commit.
func writeID() (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("write id: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// seenVersions reads "darwin/arm64=abc1234 linux/amd64=def5678": what was published for
// each platform when the script began, before it checked what production runs.
func seenVersions(text string) map[string]string {
	seen := map[string]string{}
	for _, one := range strings.Fields(text) {
		platform, version, _ := strings.Cut(one, "=")
		seen[platform] = version
	}
	return seen
}

// readManifest reads the published manifest and its tag; nil with no error when there is
// none yet.
func readManifest(ctx context.Context, r2 *attachment.R2) (*release.Manifest, string, error) {
	data, tag, err := r2.GetTagged(ctx, release.ManifestKey)
	if err != nil || tag == "" {
		return nil, "", err
	}
	var m release.Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, "", fmt.Errorf("manifest: %w", err)
	}
	return &m, tag, nil
}
