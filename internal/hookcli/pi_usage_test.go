package hookcli

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
)

const piHead = `{"type":"session","version":3,"id":"s1","timestamp":"2026-01-01T10:00:00.000Z","cwd":"/w/demo"}`

func piAt(sec int) string {
	return "2026-01-01T10:00:" + strconv.Itoa(10+sec) + ".000Z"
}

// piMsg is a message line of role with the given usage JSON ("" = none).
func piMsg(sec int, role, mdl, usage string) string {
	if usage != "" {
		usage = `,"usage":` + usage
	}
	return `{"type":"message","id":"e` + strconv.Itoa(sec) + `","timestamp":"` + piAt(sec) + `","message":{"role":"` + role +
		`","model":"` + mdl + `","responseId":"chatcmpl-1","content":[{"type":"text","text":"secret words"}]` + usage + `}}`
}

func piFile(t *testing.T, lines ...string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "s.jsonl")
	require.NoError(t, os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600))
	return p
}

func TestPiUsageOf(t *testing.T) {
	const out5 = `{"input":1,"output":5,"cacheRead":0,"cacheWrite":0}`
	one := func(sec int, mdl string) model.UsageInput {
		return model.UsageInput{At: piAt(sec), Model: mdl, In: 1, Out: 5}
	}
	tests := map[string]struct {
		lines []string
		want  []model.UsageInput
	}{
		"cache writes are split by how long they live": {
			[]string{piHead, piMsg(1, "assistant", "m", `{"input":3,"output":120,"cacheRead":5000,"cacheWrite":700,"cacheWrite1h":500,"reasoning":40}`)},
			[]model.UsageInput{{At: piAt(1), Model: "m", In: 3, Out: 120, CacheRead: 5000, Cache5m: 200, Cache1h: 500}},
		},
		"no split means five minutes": {
			[]string{piHead, piMsg(1, "assistant", "m", `{"input":0,"output":1,"cacheRead":0,"cacheWrite":70}`)},
			[]model.UsageInput{{At: piAt(1), Model: "m", Out: 1, Cache5m: 70}},
		},
		"two answers with the same response id are two requests": {
			[]string{piHead, piMsg(1, "assistant", "m", out5), piMsg(2, "assistant", "m", out5)},
			[]model.UsageInput{one(1, "m"), one(2, "m")},
		},
		"a failed request without tokens is not an answer": {
			[]string{piHead, piMsg(1, "assistant", "m", `{"input":0,"output":0,"cacheRead":0,"cacheWrite":0}`), piMsg(2, "user", "", "")},
			nil,
		},
		"a summary belongs to the model in use": {
			[]string{
				piHead, piMsg(1, "assistant", "a", out5),
				`{"type":"compaction","timestamp":"` + piAt(2) + `","summary":"secret words","usage":` + out5 + `}`,
				`{"type":"model_change","timestamp":"` + piAt(3) + `","provider":"p","modelId":"b"}`,
				`{"type":"branch_summary","timestamp":"` + piAt(4) + `","fromHook":false,"usage":` + out5 + `}`,
			},
			[]model.UsageInput{one(1, "a"), one(2, "a"), one(4, "b")},
		},
		"a model Pi does not name is unknown, not guessed": {
			[]string{
				piHead, piMsg(1, "assistant", "a", out5), piMsg(2, "toolResult", "", out5),
				`{"type":"compaction","timestamp":"` + piAt(3) + `","fromHook":true,"usage":` + out5 + `}`,
			},
			[]model.UsageInput{one(1, "a"), one(2, piUnknownModel), one(3, piUnknownModel)},
		},
		"a usage line has its own model": {
			[]string{piHead, `{"type":"usage","timestamp":"` + piAt(1) + `","kind":"cache_warm","model":"c","usage":` + out5 + `}`},
			[]model.UsageInput{one(1, "c")},
		},
		"a fork does not count its parent's requests": {
			[]string{
				`{"type":"session","id":"s1","timestamp":"` + piAt(3) + `","parentSession":"/w/parent.jsonl"}`,
				piMsg(1, "assistant", "a", out5), piMsg(2, "assistant", "a", out5), piMsg(4, "assistant", "a", out5),
			},
			[]model.UsageInput{one(4, "a")},
		},
		"a broken line is skipped": {
			[]string{piHead, `{"type":"message","usage"`, piMsg(1, "assistant", "a", out5)},
			[]model.UsageInput{one(1, "a")},
		},
		"another session's file gives nothing": {
			[]string{strings.Replace(piHead, `"s1"`, `"s2"`, 1), piMsg(1, "assistant", "a", out5)}, nil,
		},
		"a file that is not Pi's gives nothing": {[]string{piMsg(1, "assistant", "a", out5)}, nil},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, piUsageOf(piFile(t, tt.lines...), "s1"))
		})
	}
	t.Run("a half-written last line waits for the next Stop", func(t *testing.T) {
		p := piFile(t, piHead, piMsg(1, "assistant", "a", out5))
		b, err := os.ReadFile(p)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(p, append(b, piMsg(2, "assistant", "a", out5)...), 0o600)) //nolint:gosec // test temp file
		assert.Equal(t, []model.UsageInput{one(1, "a")}, piUsageOf(p, "s1"))
	})
	assert.Nil(t, piUsageOf(filepath.Join(t.TempDir(), "none"), "s1"))
}

// Stop of a Pi session uploads numbers only, once per state of the file.
func TestSendTranscript_PiSendsUsageOnly(t *testing.T) {
	var bodies []string
	status := http.StatusServiceUnavailable
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, transcriptURLPath, r.URL.Path)
		zr, err := gzip.NewReader(r.Body)
		if assert.NoError(t, err) {
			b, err := io.ReadAll(zr)
			assert.NoError(t, err)
			bodies = append(bodies, string(b))
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()
	cfg := testCfg(t, srv.URL)
	path := piFile(t, piHead, piMsg(1, "user", "", ""), piMsg(2, "assistant", "claude-sonnet-5", `{"input":7,"output":9,"cacheRead":0,"cacheWrite":0}`))
	stop, err := json.Marshal(map[string]any{"session_id": "pi-s1", "hook_event_name": "Stop", "cwd": t.TempDir(), "transcript_path": path})
	require.NoError(t, err)

	SendTranscript(t.Context(), cfg, stop) // the hub is down: sent again by the next Stop
	status = http.StatusAccepted
	SendTranscript(t.Context(), cfg, stop)
	SendTranscript(t.Context(), cfg, stop) // nothing new
	require.Len(t, bodies, 2)
	assert.True(t, strings.HasPrefix(bodies[1], `{"session_id":"pi-s1","usage_only":true,`), "the hub reads these two first: %s", bodies[1])
	assert.NotContains(t, bodies[1], "secret words")

	var in model.TranscriptInput
	require.NoError(t, json.Unmarshal([]byte(bodies[1]), &in))
	require.NotNil(t, in.Usage)
	assert.Equal(t, []model.UsageInput{{At: piAt(2), Model: "claude-sonnet-5", In: 7, Out: 9}}, *in.Usage)
	assert.Empty(t, in.Turns)
}
