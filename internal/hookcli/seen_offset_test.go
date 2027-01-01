package hookcli

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// refuseOnce is a hub that refuses one confirmation, the first after refuse was set.
func refuseOnce(t *testing.T) (cfg Config, refuse *bool, got *[][]string) {
	t.Helper()
	refuse, got = new(bool), &[][]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			IDs []string `json:"ids"`
		}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&in))
		*got = append(*got, in.IDs)
		if *refuse {
			*refuse = false
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	t.Cleanup(srv.Close)
	return testCfg(t, srv.URL), refuse, got
}

// The hub refuses the first confirmation. Then more is written than a first scan reads, and
// the message is still confirmed.
func TestSendSeen_TheFirstPostFailsAndMuchIsWritten(t *testing.T) {
	cfg, refuse, got := refuseOnce(t)
	tr := filepath.Join(t.TempDir(), "t.jsonl")
	SendSeen(context.Background(), cfg, seenPayload(t, tr))
	require.NoFileExists(t, offsetFile(cfg, "s1"), "no transcript yet")

	writeLines(t, tr, `{"type":"user","message":{"content":"(hero-msg:`+idA+`)"}}`)
	*refuse = true
	SendSeen(context.Background(), cfg, seenPayload(t, tr))
	writeLines(t, tr, `{"type":"assistant","message":{"content":"`+strings.Repeat("x", seenFirstTail)+`"}}`)
	SendSeen(context.Background(), cfg, seenPayload(t, tr))
	SendSeen(context.Background(), cfg, seenPayload(t, tr))
	assert.Equal(t, [][]string{{idA}, {idA}}, *got)
}

// The transcript is written anew, shorter, and the post of its first scan fails. It then
// grows past the old position.
func TestSendSeen_AShorterTranscriptWhosePostFails(t *testing.T) {
	cfg, refuse, got := refuseOnce(t)
	tr := filepath.Join(t.TempDir(), "t.jsonl")
	filler := `{"type":"assistant","message":{"content":"` + strings.Repeat("x", 500) + `"}}`
	writeLines(t, tr, filler)
	SendSeen(context.Background(), cfg, seenPayload(t, tr))

	require.NoError(t, os.Remove(tr))
	writeLines(t, tr, `{"type":"user","message":{"content":"(hero-msg:`+idA+`)"}}`)
	*refuse = true
	SendSeen(context.Background(), cfg, seenPayload(t, tr))
	writeLines(t, tr, filler)
	SendSeen(context.Background(), cfg, seenPayload(t, tr))
	assert.Equal(t, [][]string{{idA}, {idA}}, *got)
}

// The first child of a session has begun and much is written before it saves. The second one
// goes on from where the first one began, without a file and with an empty one.
func TestSendSeen_ASecondChildWaitsForTheFirst(t *testing.T) {
	for name, empty := range map[string]bool{"no file": false, "an empty file of an older version": true} {
		t.Run(name, func(t *testing.T) {
			cfg, _, got := refuseOnce(t)
			tr, state := filepath.Join(t.TempDir(), "t.jsonl"), offsetFile(cfg, "s1")
			if empty {
				require.NoError(t, os.WriteFile(state, nil, 0o600))
			}
			unlock, err := lockSeen(t.Context(), state)
			require.NoError(t, err)
			writeLines(t, tr, `{"type":"user","message":{"content":"(hero-msg:`+idA+`)"}}`,
				`{"type":"assistant","message":{"content":"`+strings.Repeat("x", seenFirstTail)+`"}}`)
			second := make(chan error, 1)
			go func() { second <- sendSeen(context.Background(), cfg, seenPayload(t, tr)) }()
			select {
			case err = <-second:
				t.Fatalf("it did not wait: %v", err)
			case <-time.After(100 * time.Millisecond):
			}
			require.NoError(t, savePosition(state, position{sum: sumOf(sha256.New())})) // and its post fails
			unlock()
			require.NoError(t, <-second)
			assert.Equal(t, [][]string{{idA}}, *got)
		})
	}
}

// The transcript is replaced by a longer one while the hub takes the ids of the old one.
func TestSendSeen_WrittenAnewDuringAPost(t *testing.T) {
	tr := filepath.Join(t.TempDir(), "t.jsonl")
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			IDs []string `json:"ids"`
		}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&in))
		if got = append(got, in.IDs...); len(got) == 1 {
			replaceTranscript(t, tr)
		}
	}))
	t.Cleanup(srv.Close)
	cfg := testCfg(t, srv.URL)
	writeLines(t, tr, `{"type":"user","message":{"content":"(hero-msg:`+idA+`)"}}`)
	SendSeen(context.Background(), cfg, seenPayload(t, tr))
	SendSeen(context.Background(), cfg, seenPayload(t, tr))
	SendSeen(context.Background(), cfg, seenPayload(t, tr))
	assert.Equal(t, []string{idA, idB}, got)
}

// The same between two events.
func TestSendSeen_WrittenAnewAndLonger(t *testing.T) {
	cfg, _, got := refuseOnce(t)
	tr := filepath.Join(t.TempDir(), "t.jsonl")
	writeLines(t, tr, `{"type":"user","message":{"content":"(hero-msg:`+idA+`)"}}`)
	SendSeen(context.Background(), cfg, seenPayload(t, tr))
	replaceTranscript(t, tr)
	SendSeen(context.Background(), cfg, seenPayload(t, tr))
	assert.Equal(t, [][]string{{idA}, {idB}}, *got)
}

// replaceTranscript puts a message at the start of a new transcript, longer than the old one.
func replaceTranscript(t *testing.T, path string) {
	t.Helper()
	assert.NoError(t, os.WriteFile(path, []byte(`{"type":"user","message":{"content":"(hero-msg:`+idB+`)"}}`+"\n"+
		`{"type":"assistant","message":{"content":"`+strings.Repeat("x", 500)+`"}}`+"\n"), 0o600))
}

func TestSendSeen_AStateFolderThatCannotBeWritten(t *testing.T) {
	cfg, _, got := refuseOnce(t)
	cfg.StateDir = filepath.Join(t.TempDir(), "missing")
	tr := filepath.Join(t.TempDir(), "t.jsonl")
	writeLines(t, tr, `{"type":"user","message":{"content":"(hero-msg:`+idA+`)"}}`)
	require.ErrorContains(t, sendSeen(t.Context(), cfg, seenPayload(t, tr)), "open the lock")
	assert.Equal(t, [][]string{{idA}}, *got, "it is confirmed all the same")
}

// An earlier id is replaced by one of the same length, and all the text behind it stays.
func TestSendSeen_OnlyAnEarlierIDChanged(t *testing.T) {
	user := func(id string) string { return `{"type":"user","message":{"content":"(hero-msg:` + id + `)"}}` }
	long, short := `{"type":"assistant","message":{"content":"`+strings.Repeat("x", 2*seenFirstTail)+`"}}`, `{"type":"assistant"}`
	for name, tc := range map[string]struct{ during, legacy bool }{
		"between two events": {}, "during the post": {during: true}, "a position of an older version": {legacy: true},
	} {
		t.Run(name, func(t *testing.T) {
			tr := filepath.Join(t.TempDir(), "t.jsonl")
			change := func() {
				b, err := os.ReadFile(tr) //nolint:gosec // a file of the test
				if assert.NoError(t, err) {
					assert.NoError(t, os.WriteFile(tr, []byte(strings.Replace(string(b), idA, idB, 1)), 0o600))
				}
			}
			var got []string
			srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				var in struct {
					IDs []string `json:"ids"`
				}
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&in))
				if got = append(got, in.IDs...); tc.during && len(got) == 1 {
					change()
				}
			}))
			t.Cleanup(srv.Close)
			cfg := testCfg(t, srv.URL)
			writeLines(t, tr, user(idA))
			require.NoError(t, sendSeen(t.Context(), cfg, seenPayload(t, tr)))
			writeLines(t, tr, long) // more than a first scan reads
			if !tc.during {
				require.NoError(t, sendSeen(t.Context(), cfg, seenPayload(t, tr)))
				writeLines(t, tr, short)
				require.NoError(t, sendSeen(t.Context(), cfg, seenPayload(t, tr)))
				change()
			}
			if state := offsetFile(cfg, "s1"); tc.legacy {
				require.NoError(t, os.WriteFile(state, []byte(strconv.FormatInt(readOffset(state), 10)), 0o600))
			}
			require.NoError(t, sendSeen(t.Context(), cfg, seenPayload(t, tr)))
			require.NoError(t, sendSeen(t.Context(), cfg, seenPayload(t, tr)))
			assert.Equal(t, []string{idA, idB}, got)
		})
	}
}

// A position that cannot be read is not replaced by that of a first scan.
func TestSendSeen_APositionThatCannotBeRead(t *testing.T) {
	cfg, _, got := refuseOnce(t)
	tr, state := filepath.Join(t.TempDir(), "t.jsonl"), offsetFile(cfg, "s1")
	require.NoError(t, os.Mkdir(state, 0o700))
	writeLines(t, tr, `{"type":"user","message":{"content":"(hero-msg:`+idA+`)"}}`)
	require.ErrorContains(t, sendSeen(t.Context(), cfg, seenPayload(t, tr)), "read the read position")
	assert.Empty(t, *got)
	assert.DirExists(t, state)
}

func TestErrorLog_BeginsAnewWhenItIsLong(t *testing.T) {
	dir := t.TempDir()
	for _, want := range []int64{maxErrorLog + 1, 3} {
		f, err := errorLog(dir)
		require.NoError(t, err)
		_, err = f.Write(make([]byte, want))
		require.NoError(t, err)
		st, err := f.Stat()
		require.NoError(t, err)
		assert.Equal(t, want, st.Size())
		require.NoError(t, f.Close())
	}
}

// One child saves again and again while another one reads.
func TestSaveOffset_NeverReadHalfWritten(t *testing.T) {
	state := filepath.Join(t.TempDir(), "s1.off")
	require.NoError(t, savePosition(state, position{off: 1}))
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range int64(2000) {
			assert.NoError(t, savePosition(state, position{off: 1 + i%2*1_000_000}))
		}
	}()
	for reading := true; reading; {
		select {
		case <-done:
			reading = false
		default:
		}
		require.Contains(t, []int64{1, 1_000_001}, readOffset(state))
	}
	assert.Equal(t, []string{state}, offsetFiles(t, state), "nothing temporary is left")
}

func offsetFiles(t *testing.T, state string) []string {
	t.Helper()
	files, err := filepath.Glob(state + "*")
	require.NoError(t, err)
	return files
}
