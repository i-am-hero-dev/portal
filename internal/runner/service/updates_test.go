package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/release"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
)

// releases is the stored manifest, "" when there is none, and the links to the binaries.
type releases struct {
	manifest string
	reads    int
}

func (f *releases) read(context.Context) (*release.Manifest, error) {
	f.reads++
	if f.manifest == "" {
		return nil, nil
	}
	var m release.Manifest
	if err := json.Unmarshal([]byte(f.manifest), &m); err != nil {
		return nil, err
	}
	return &m, nil
}

func newTestUpdates(t *testing.T, f *releases) *Updates {
	t.Helper()
	manifests, store := svcmocks.NewManifestReader(t), svcmocks.NewReleaseStore(t)
	manifests.EXPECT().Read(mock.Anything).RunAndReturn(f.read).Maybe()
	store.EXPECT().URL(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, key, _ string, _ bool) (string, error) {
		return "https://bucket.test/" + key + "?sig=x", nil
	}).Maybe()
	return NewUpdates(store, manifests, zap.NewNop())
}

const testManifest = `{"version":"bbbbbbb","commitTime":"2026-12-12T12:00:00Z","files":{"darwin/arm64":{"key":"runner/bbbbbbb/iamhero-darwin-arm64","sha256":"00","sig":"s"}}}`

// A runner on another version and a released platform gets the update
// with a link; the same version, another platform or no platform get none.
func TestUpdates_For(t *testing.T) {
	store := &releases{manifest: testManifest}
	u := newTestUpdates(t, store)
	ctx := context.Background()

	got := u.For(ctx, "darwin/arm64", "aaaaaaa")
	require.NotNil(t, got)
	require.Equal(t, "bbbbbbb", got.Version)
	require.Equal(t, "https://bucket.test/runner/bbbbbbb/iamhero-darwin-arm64?sig=x", got.URL)
	require.Equal(t, "s", got.Sig)

	require.Nil(t, u.For(ctx, "darwin/arm64", "bbbbbbb"), "already on it")
	require.Nil(t, u.For(ctx, "linux/amd64", "aaaaaaa"), "no binary for that platform")
	require.Nil(t, u.For(ctx, "", "aaaaaaa"), "older runner without a platform")
	require.Equal(t, 3, store.reads, "reads only the stored manifest")

	var none *Updates
	require.Nil(t, none.For(ctx, "darwin/arm64", "aaaaaaa"), "no R2: no updates")
}

// No manifest yet: no update. The next call sees a copy stored by the waiter.
func TestUpdates_NoManifest(t *testing.T) {
	store := &releases{}
	u := newTestUpdates(t, store)
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	u.timeFn = func() time.Time { return now }
	require.Nil(t, u.For(context.Background(), "darwin/arm64", "aaaaaaa"))
	store.manifest = testManifest
	require.NotNil(t, u.For(context.Background(), "darwin/arm64", "aaaaaaa"))
}

// A release is offered an hour after it was published, so deploys in a row
// restart runners once; an urgent one at once.
func TestUpdates_SettleHour(t *testing.T) {
	published := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	manifest := `{"version":"bbbbbbb","publishedAt":"2026-12-12T12:00:00Z","files":{"darwin/arm64":{"key":"k","sha256":"00","sig":"s"}}}`
	store := &releases{manifest: manifest}
	u := newTestUpdates(t, store)
	now := published.Add(59 * time.Minute)
	u.timeFn = func() time.Time { return now }
	require.Nil(t, u.For(context.Background(), "darwin/arm64", "aaaaaaa"), "still settling")
	now = published.Add(61 * time.Minute)
	require.NotNil(t, u.For(context.Background(), "darwin/arm64", "aaaaaaa"))

	urgent := newTestUpdates(t, &releases{manifest: `{"version":"bbbbbbb","publishedAt":"2026-12-12T12:00:00Z","urgent":true,"files":{"darwin/arm64":{"key":"k","sha256":"00","sig":"s"}}}`})
	urgent.timeFn = func() time.Time { return published.Add(time.Minute) }
	require.NotNil(t, urgent.For(context.Background(), "darwin/arm64", "aaaaaaa"), "urgent: at once")
}

// Latest ignores the caller's version and the settle hour: a machine
// installing the CLI wants the newest binary now.
func TestUpdates_Latest(t *testing.T) {
	manifest := `{"version":"bbbbbbb","publishedAt":"2026-12-12T12:00:00Z","files":{"darwin/arm64":{"key":"runner/b/darwin-arm64","sha256":"ab","sig":"s"}}}`
	u := newTestUpdates(t, &releases{manifest: manifest})
	u.timeFn = func() time.Time { return time.Date(2026, 12, 12, 12, 5, 0, 0, time.UTC) } // 5 min after publishing
	ctx := context.Background()

	require.Nil(t, u.For(ctx, "darwin/arm64", "aaaaaaa"), "a runner waits out the settle hour")
	got := u.Latest(ctx, "darwin/arm64")
	require.NotNil(t, got)
	require.Equal(t, "bbbbbbb", got.Version)
	require.Equal(t, "ab", got.SHA256)
	require.Equal(t, "https://bucket.test/runner/b/darwin-arm64?sig=x", got.URL)

	require.Nil(t, u.Latest(ctx, "linux/amd64"), "no binary for that platform")
	require.Nil(t, u.Latest(ctx, ""))
	var none *Updates
	require.Nil(t, none.Latest(ctx, "darwin/arm64"), "no R2: no release")
}

// relManifest is a one-platform release published at the given time.
func relManifest(version string, published time.Time, prev ...release.Manifest) release.Manifest {
	return release.Manifest{
		Version: version, PublishedAt: published, Previous: prev,
		Files: map[string]release.File{"darwin/arm64": {Key: "k/" + version, SHA256: "00", Sig: "s"}},
	}
}

func offeredVersion(t *testing.T, m release.Manifest, now time.Time) string {
	t.Helper()
	body, err := json.Marshal(m)
	require.NoError(t, err)
	u := newTestUpdates(t, &releases{manifest: string(body)})
	u.timeFn = func() time.Time { return now }
	up := u.For(context.Background(), "darwin/arm64", "0000000")
	if up == nil {
		return ""
	}
	return up.Version
}

// A burst of deploys still reaches runners: A (00:00), B (00:40), C (01:20).
// At 01:05 the manifest is B with A kept, and A has settled.
func TestUpdates_BurstOfDeploysStillOffersTheSettledRelease(t *testing.T) {
	t0 := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	a := relManifest("aaaaaaa", t0)
	b := relManifest("bbbbbbb", t0.Add(40*time.Minute), a)
	require.Equal(t, "aaaaaaa", offeredVersion(t, b, t0.Add(65*time.Minute)))
	// C replaced B at 01:20; the history keeps A and B.
	c := relManifest("ccccccc", t0.Add(80*time.Minute), b, a)
	b.Previous = nil
	c.Previous = []release.Manifest{b, a}
	require.Equal(t, "aaaaaaa", offeredVersion(t, c, t0.Add(85*time.Minute)))
	// Nothing settled yet: no offer.
	require.Equal(t, "", offeredVersion(t, relManifest("ddddddd", t0), t0.Add(10*time.Minute)))
}

// Two quick deploys restart a runner once, on the newest: A (00:00) and
// B (00:10); at 01:15 both are old and only B is offered.
func TestUpdates_OneRestartPerBurst(t *testing.T) {
	t0 := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	a := relManifest("aaaaaaa", t0)
	b := relManifest("bbbbbbb", t0.Add(10*time.Minute), a)
	require.Equal(t, "bbbbbbb", offeredVersion(t, b, t0.Add(75*time.Minute)))
}

// A runner on B while the hub selects the older settled A gets nothing.
func TestUpdates_RunnerOnNewerThanSettledGetsNothing(t *testing.T) {
	t0 := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	a := relManifest("aaaaaaa", t0)
	b := relManifest("bbbbbbb", t0.Add(40*time.Minute), a)
	body, err := json.Marshal(b)
	require.NoError(t, err)
	u := newTestUpdates(t, &releases{manifest: string(body)})
	u.timeFn = func() time.Time { return t0.Add(65 * time.Minute) }
	require.Nil(t, u.For(context.Background(), "darwin/arm64", "bbbbbbb"))
}
