package model_test

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/errx"
)

func gzipped(t testing.TB, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, err := zw.Write([]byte(s))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

const turnJSON = `{"at":"2026-11-26T10:00:00Z","role":"user","text":"hi"}`

func TestReadTranscriptHead(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		want string // session id, or "" for a refusal
	}{
		"usual order":              {`{"session_id":"s1","event":"Stop","turns":[` + turnJSON + `]}`, "s1"},
		"turns before session id":  {`{"turns":[` + turnJSON + `],"session_id":"s2"}`, "s2"},
		"unusable turns skipped":   {`{"session_id":"s3","turns":[{"role":"system","text":"x"},{"role":"user","text":"  "},` + turnJSON + `]}`, "s3"},
		"unknown fields skipped":   {`{"x":{"a":[1,2,{"b":null}]},"session_id":"s4","turns":[` + turnJSON + `]}`, "s4"},
		"the rest is not read":     {`{"session_id":"s5","turns":[` + turnJSON + `, this is not json`, "s5"},
		"no session id":            {`{"turns":[` + turnJSON + `]}`, ""},
		"empty session id":         {`{"session_id":"","turns":[` + turnJSON + `]}`, ""},
		"session id too long":      {`{"session_id":"` + strings.Repeat("a", 300) + `","turns":[` + turnJSON + `]}`, ""},
		"session id not a string":  {`{"session_id":5,"turns":[` + turnJSON + `]}`, ""},
		"no turns":                 {`{"session_id":"s6"}`, ""},
		"empty turns":              {`{"session_id":"s6","turns":[]}`, ""},
		"turns null":               {`{"session_id":"s6","turns":null}`, ""},
		"turns an object":          {`{"session_id":"s6","turns":{"a":1}}`, ""},
		"no usable turn":           {`{"session_id":"s6","turns":[{"role":"system","text":"x"}]}`, ""},
		"not an object":            {`[1,2]`, ""},
		"not json":                 {`nope`, ""},
		"cut off before the turns": {`{"session_id":"s7","tu`, ""},
	} {
		for _, isGzip := range []bool{false, true} {
			name := name
			t.Run(name, func(t *testing.T) {
				raw := []byte(tc.body)
				if isGzip {
					raw = gzipped(t, tc.body)
				}
				got, err := model.ReadTranscriptHead(raw, isGzip)
				if tc.want == "" {
					require.Error(t, err)
					assert.True(t, errx.IsDomainError(err), "a bad body is a 422, not a 500: %v", err)
					return
				}
				require.NoError(t, err)
				assert.Equal(t, tc.want, got)
			})
		}
	}
}

func TestReadTranscriptHead_BrokenGzipIsRefused(t *testing.T) {
	_, err := model.ReadTranscriptHead([]byte("not gzip at all"), true)
	require.Error(t, err)
	assert.True(t, errx.IsDomainError(err))
}

// A zip bomb is tiny on the wire and huge once inflated: the read stops at the
// cap, so it costs 8 MB of reading at most, and the body is refused.
func TestReadTranscriptHead_ZipBombStopsAtTheCap(t *testing.T) {
	bomb := gzipped(t, `{"session_id":"s1","pad":"`+strings.Repeat("a", 3*model.MaxTranscriptBytes)+`"}`)
	require.Less(t, len(bomb), 64<<10, "the bomb is small on the wire")
	_, err := model.ReadTranscriptHead(bomb, true)
	require.Error(t, err)
	assert.True(t, errx.IsDomainError(err))
}

// The point of the function: its cost does not follow the length of the
// session. A body of 4000 long turns is read as fast as one of 4.
func TestReadTranscriptHead_CostDoesNotGrowWithTheSession(t *testing.T) {
	build := func(n int) []byte {
		in := model.TranscriptInput{SessionID: "s1", Event: "Stop"}
		for i := 0; i < n; i++ {
			in.Turns = append(in.Turns, model.TurnInput{At: "2026-11-26T10:00:00Z", Role: "assistant", Text: strings.Repeat("word ", 400)})
		}
		b, err := json.Marshal(in)
		require.NoError(t, err)
		return gzipped(t, string(b))
	}
	small, big := build(4), build(3000)
	timeIt := func(raw []byte) time.Duration {
		best := time.Hour
		for range 5 {
			st := time.Now()
			_, err := model.ReadTranscriptHead(raw, true)
			require.NoError(t, err)
			best = min(best, time.Since(st))
		}
		return best
	}
	// Generous: the small body is microseconds, and a full decode of the big
	// one would be 1000 times that.
	assert.Less(t, timeIt(big), 20*timeIt(small)+2*time.Millisecond)
}
