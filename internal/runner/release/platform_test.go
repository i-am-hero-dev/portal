package release

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const mac, linux = "darwin/arm64", "linux/amd64"

func releaseOf(version string, at time.Time, platforms ...string) Manifest {
	m := Manifest{Version: version, PublishedAt: at, Files: map[string]File{}}
	for _, p := range platforms {
		m.Files[p] = File{Key: version + "/" + p}
	}
	return m
}

// Releases for Linux alone follow one for both: Macs keep theirs, however many come.
func TestManifest_APlatformThatIsBehind(t *testing.T) {
	t0 := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	cur := releaseOf("aaaaaaa", t0, mac, linux)
	for i := 1; i <= 2*maxHistory; i++ {
		at := t0.Add(time.Duration(i) * 2 * time.Hour)
		next := releaseOf("bbbbbb"+string(rune('a'+i)), at, linux)
		next.WithHistory(&cur, at)
		cur = next
		require.LessOrEqual(t, len(cur.Previous), 2, "the settled one of Linux and the one of the Macs")
		require.Equal(t, "aaaaaaa", cur.For(mac).Version)
		assert.Equal(t, next.Version, cur.For(linux).Version)
		assert.Equal(t, "aaaaaaa", cur.For(mac).Offered(at, "0000000").Version)
	}
	assert.Nil(t, cur.For(mac).Offered(t0.Add(100*time.Hour), "aaaaaaa"), "already on it")
	assert.Nil(t, cur.For("linux/arm64"))

	// The Mac publishes the commit that Linux has: the newest of both.
	at := t0.Add(100 * time.Hour)
	both := releaseOf(cur.Version, at, mac, linux)
	both.WithHistory(&cur, at)
	assert.Equal(t, cur.Version, both.For(mac).Version)
	assert.Equal(t, "aaaaaaa", both.For(mac).Offered(at.Add(time.Minute), "0000000").Version, "until it has settled")
	assert.Nil(t, both.For(linux).Offered(at.Add(time.Minute), cur.Version))
	assert.Equal(t, cur.Version, both.For(mac).Offered(at.Add(SettleTime), "aaaaaaa").Version)
}

// The release of the Macs has not settled when one for Linux alone follows.
func TestManifest_TheReleaseOfOnePlatformStillSettles(t *testing.T) {
	t0 := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	a, b, c := releaseOf("aaaaaaa", t0, mac, linux), releaseOf("bbbbbbb", t0.Add(2*time.Hour), mac, linux), releaseOf("ccccccc", t0.Add(150*time.Minute), linux)
	b.WithHistory(&a, b.PublishedAt)
	c.WithHistory(&b, c.PublishedAt)
	require.Equal(t, []string{"bbbbbbb", "aaaaaaa"}, versions(c.Previous))
	assert.Equal(t, "aaaaaaa", c.For(mac).Offered(c.PublishedAt, "0000000").Version)
	assert.Equal(t, "bbbbbbb", c.For(mac).Offered(b.PublishedAt.Add(SettleTime), "0000000").Version)
}
