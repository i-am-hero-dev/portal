package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/runner/release"
)

const mac, linux = "darwin/arm64", "linux/amd64"

// bucket keeps one object, as S3 does with If-Match and If-None-Match. afterRead runs
// between the read of a writer and its write.
type bucket struct {
	body       []byte
	version    int
	puts       int
	afterRead  func()
	loseAnswer bool // of the next write, which is done all the same
	// beforePut sees the manifest that a writer tries to store, right before the store.
	beforePut func(attempt *release.Manifest)
}

func (b *bucket) set(t *testing.T, m *release.Manifest) {
	t.Helper()
	body, err := json.Marshal(m)
	require.NoError(t, err)
	b.body = body
	b.version++
}

func (b *bucket) tag() string { return fmt.Sprintf(`"v%d"`, b.version) }

func (b *bucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodPut:
		b.puts++
		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if n, nerr := strconv.Atoi(r.Header.Get("X-Amz-Decoded-Content-Length")); nerr == nil {
			// One signed chunk: its size and signature on a line, then the data.
			_, body, _ = bytes.Cut(body, []byte("\r\n"))
			body = body[:min(n, len(body))]
		}
		if b.beforePut != nil {
			var attempt release.Manifest
			if json.Unmarshal(body, &attempt) == nil {
				b.beforePut(&attempt)
			}
		}
		match, none := r.Header.Get("If-Match"), r.Header.Get("If-None-Match")
		if match == "" && none == "" || match != "" && match != b.tag() || none == "*" && b.body != nil {
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		b.body = body
		b.version++
		if b.loseAnswer {
			b.loseAnswer = false
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("ETag", b.tag())
	case b.body == nil:
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `<Error><Code>NoSuchKey</Code></Error>`)
		b.read()
	default:
		w.Header().Set("ETag", b.tag())
		w.Header().Set("Last-Modified", "Sat, 12 Dec 2026 00:00:00 GMT")
		w.Header().Set("Content-Length", fmt.Sprint(len(b.body)))
		_, _ = w.Write(b.body) //nolint:errcheck // the client would see it
		b.read()
	}
}

func (b *bucket) read() {
	if b.afterRead != nil {
		b.afterRead()
	}
}

func newBucket(t *testing.T) (*bucket, *attachment.R2) {
	t.Helper()
	b := &bucket{}
	srv := httptest.NewServer(b)
	t.Cleanup(srv.Close)
	r2, err := attachment.NewR2(srv.URL, "acme", "id", "secret")
	require.NoError(t, err)
	return b, r2
}

func build(name string, hour int, platforms ...string) *release.Manifest {
	at := time.Date(2026, 12, 12, hour, 0, 0, 0, time.UTC)
	m := &release.Manifest{Version: name, CommitTime: at, PublishedAt: at, Files: map[string]release.File{}}
	for _, p := range platforms {
		m.Files[p] = release.File{Key: name}
	}
	return m
}

func (b *bucket) has(t *testing.T, platform string) string {
	t.Helper()
	var m release.Manifest
	require.NoError(t, json.Unmarshal(b.body, &m))
	if m := m.For(platform); m != nil {
		return m.Version
	}
	return ""
}

// Both saw A. The other one writes after this one has read the manifest.
func TestPutManifest_TheOtherWriterCameFirst(t *testing.T) {
	seen := seenVersions("darwin/arm64=aaaaaaa linux/amd64=aaaaaaa ")
	for name, c := range map[string]struct {
		other, own *release.Manifest
		mac, linux string
		nothing    bool
		puts       int
	}{
		"the Mac, then the deploy":       {other: build("bbbbbbb", 2, mac, linux), own: build("bbbbbbb", 2, linux), mac: "bbbbbbb", linux: "bbbbbbb", nothing: true, puts: 1},
		"the deploy, then the Mac":       {other: build("bbbbbbb", 2, linux), own: build("bbbbbbb", 2, mac, linux), mac: "bbbbbbb", linux: "bbbbbbb", puts: 2},
		"a newer deploy, then the Mac":   {other: build("ccccccc", 3, linux), own: build("bbbbbbb", 2, mac, linux), mac: "bbbbbbb", linux: "ccccccc", puts: 2},
		"the Mac, then the newer deploy": {other: build("bbbbbbb", 2, mac, linux), own: build("ccccccc", 3, linux), mac: "bbbbbbb", linux: "ccccccc", puts: 2},
	} {
		t.Run(name, func(t *testing.T) {
			b, r2 := newBucket(t)
			a := build("aaaaaaa", 1, mac, linux)
			b.set(t, a)
			b.afterRead = func() {
				b.afterRead = nil
				b.set(t, c.other.Merge(a, seen, c.other.PublishedAt, byName))
			}
			stored, err := putManifest(t.Context(), r2, c.own, seen, byName)
			require.NoError(t, err)
			assert.Equal(t, c.nothing, stored == nil)
			assert.Equal(t, c.mac, b.has(t, mac))
			assert.Equal(t, c.linux, b.has(t, linux))
			assert.Equal(t, c.puts, b.puts)
		})
	}
}

func TestPutManifest_TheFirstOfAll(t *testing.T) {
	b, r2 := newBucket(t)
	b.afterRead = func() {
		b.afterRead = nil
		b.set(t, build("aaaaaaa", 1, mac))
	}
	_, err := putManifest(t.Context(), r2, build("bbbbbbb", 2, linux), seenVersions("linux/amd64= "), byName)
	require.NoError(t, err)
	assert.Equal(t, "aaaaaaa", b.has(t, mac), "written while there was none")
	assert.Equal(t, "bbbbbbb", b.has(t, linux))
}

func TestPutManifest_TheAnswerIsLost(t *testing.T) {
	b, r2 := newBucket(t)
	b.set(t, build("aaaaaaa", 1, mac, linux))
	b.loseAnswer = true
	stored, err := putManifest(t.Context(), r2, build("bbbbbbb", 2, linux), seenVersions("linux/amd64=aaaaaaa"), byName)
	require.NoError(t, err)
	require.NotNil(t, stored, "it was this run that published")
	assert.Equal(t, "bbbbbbb", b.has(t, linux))
	assert.Equal(t, 2, b.puts, "the client tried again by itself")
}

func TestPutManifest_GivesUp(t *testing.T) {
	b, r2 := newBucket(t)
	b.set(t, build("aaaaaaa", 1, mac, linux))
	b.afterRead = func() { b.version++ }
	_, err := putManifest(t.Context(), r2, build("bbbbbbb", 2, linux), nil, byName)
	require.ErrorIs(t, err, attachment.ErrChanged)
	assert.Equal(t, "aaaaaaa", b.has(t, linux))
	assert.Equal(t, maxTries, b.puts)
}

// byName orders the commits of the tests as aaaaaaa, bbbbbbb, ccccccc.
func byName(newer, older string) bool { return newer > older }

// The deploy publishes B for Linux and the Mac B for both, in the same instant. The
// deploy wins the write, and the answer of the Mac is lost: the Mac must not take the
// deploy's write, of the same version and time, for its own.
func TestPutManifest_ALostAnswerIsNotTheOtherWrite(t *testing.T) {
	b, r2 := newBucket(t)
	b.set(t, build("aaaaaaa", 1, mac, linux))
	seen := seenVersions("darwin/arm64=aaaaaaa linux/amd64=aaaaaaa")
	b.beforePut = func(attempt *release.Manifest) {
		b.beforePut = nil
		// The deploy stores B for Linux with the very version and time of the Mac's try.
		deploy := build("bbbbbbb", 2, linux).Merge(build("aaaaaaa", 1, mac, linux), seen, attempt.PublishedAt, byName)
		deploy.WriteID = "deploy"
		b.set(t, deploy)
	}
	stored, err := putManifest(t.Context(), r2, build("bbbbbbb", 2, mac, linux), seen, byName)
	require.NoError(t, err)
	require.NotNil(t, stored)
	assert.Equal(t, "bbbbbbb", b.has(t, mac), "the Mac build is published")
}
