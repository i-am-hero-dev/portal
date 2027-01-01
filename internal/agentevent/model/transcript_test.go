package model_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
)

var now = time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

func in(turns ...model.TurnInput) *model.TranscriptInput {
	return &model.TranscriptInput{SessionID: "s1", Turns: turns}
}

func TestRedact(t *testing.T) {
	//nolint:gosec // fake secrets: they are the redaction test input
	for name, s := range map[string]string{
		"key=value":  "api_key=abc123",
		"password":   "password: hunter2",
		"sk":         "sk-" + strings.Repeat("a", 20),
		"github":     "ghp_" + strings.Repeat("b", 25),
		"ihr token":  "ihr_" + strings.Repeat("c", 20),
		"aws":        "AKIA" + strings.Repeat("D", 16),
		"slack":      "xoxb-1234567890-abc",
		"bearer":     "Authorization: Bearer abcdef123456",
		"json style": `{"token": "abc123"}`,
		"pem":        "-----BEGIN RSA PRIVATE KEY-----\nMIIE\n-----END RSA PRIVATE KEY-----",
	} {
		t.Run(name, func(t *testing.T) {
			out := model.Redact("before " + s + " after")
			assert.Contains(t, out, model.Redacted)
			assert.True(t, strings.HasPrefix(out, "before "))
			for _, leak := range []string{"abc123", "hunter2", "MIIE", "abcdef123456", "1234567890"} {
				assert.NotContains(t, out, leak)
			}
		})
	}
	assert.Equal(t, "plain text", model.Redact("plain text"))
}

func TestCleanInput_KeepsJSONValidAndRedactsByKey(t *testing.T) {
	raw := `{"command":"curl -H 'Authorization: Bearer abcdef123456' <x> & y","api_key":"plain","nested":{"password":"pw"},"n":5}`
	out := model.CleanInput(raw, model.MaxToolInput)
	var back map[string]any
	require.NoError(t, json.Unmarshal([]byte(out), &back), "still valid JSON: %s", out)
	assert.Equal(t, model.Redacted, back["api_key"])
	assert.Equal(t, model.Redacted, back["nested"].(map[string]any)["password"])
	assert.NotContains(t, out, "abcdef123456")
	assert.Contains(t, out, "<x> & y", "no HTML escaping of commands")
	assert.EqualValues(t, 5, back["n"])

	cut := model.CleanInput(`{"command":"`+strings.Repeat("x", 200)+`"}`, 50)
	assert.True(t, strings.HasSuffix(cut, "…[truncated]"))
	assert.Contains(t, model.CleanInput("not json token=abc", 100), model.Redacted, "non-JSON falls back to text redaction")
}

func TestNewTranscript(t *testing.T) {
	long := strings.Repeat("я", model.MaxTurnText) // 2 bytes per rune: cut must not split one
	tests := []struct {
		name  string
		input *model.TranscriptInput
		check func(t *testing.T, tr *model.Transcript)
	}{
		{"drops unknown roles and empty turns", in(
			model.TurnInput{At: "2026-11-26T10:00:00Z", Role: "system", Text: "x"},
			model.TurnInput{At: "2026-11-26T10:00:01Z", Role: "user", Text: "  "},
			model.TurnInput{At: "2026-11-26T10:00:02Z", Role: "tool"},
			model.TurnInput{At: "2026-11-26T10:00:03Z", Role: "user", Text: "hi"},
		), func(t *testing.T, tr *model.Transcript) {
			require.Len(t, tr.Turns, 1)
			assert.Equal(t, "hi", tr.Turns[0].Text)
		}},
		{"orders by time and fills start and last", in(
			model.TurnInput{At: "2026-11-26T10:05:00Z", Role: "assistant", Text: "b"},
			model.TurnInput{At: "2026-11-26T10:00:00Z", Role: "user", Text: "a"},
		), func(t *testing.T, tr *model.Transcript) {
			assert.Equal(t, "a", tr.Turns[0].Text)
			assert.Equal(t, time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC), tr.StartedAt)
			assert.Equal(t, time.Date(2026, 11, 26, 10, 5, 0, 0, time.UTC), tr.LastAt)
			assert.Equal(t, []time.Time{tr.StartedAt, tr.LastAt}, tr.TurnTimes)
		}},
		//nolint:gosec // fake credentials in a URL: redaction test input
		{"redacts text, tool input and git remote", &model.TranscriptInput{
			SessionID: "s1", GitRemote: "https://user:token=abc@host/x.git",
			Turns: []model.TurnInput{
				{At: "2026-11-26T10:00:00Z", Role: "user", Text: "use sk-" + strings.Repeat("a", 20)},
				{At: "2026-11-26T10:00:01Z", Role: "tool", Tool: "Bash", Input: `{"command":"echo password=hunter2"}`},
			},
		}, func(t *testing.T, tr *model.Transcript) {
			assert.NotContains(t, tr.Turns[0].Text, "sk-")
			assert.NotContains(t, tr.Turns[1].Input, "hunter2")
			assert.NotContains(t, tr.GitRemote, "abc")
		}},
		{"caps fields without splitting a rune", in(
			model.TurnInput{At: "2026-11-26T10:00:00Z", Role: "user", Text: long},
		), func(t *testing.T, tr *model.Transcript) {
			assert.True(t, strings.HasSuffix(tr.Turns[0].Text, "…[truncated]"))
			assert.LessOrEqual(t, len(tr.Turns[0].Text), model.MaxTurnText+len("…[truncated]"))
			assert.True(t, strings.ToValidUTF8(tr.Turns[0].Text, "?") == tr.Turns[0].Text)
		}},
		{"missing or broken time takes the previous turn's", in(
			model.TurnInput{At: "2026-11-26T10:00:00Z", Role: "user", Text: "a"},
			model.TurnInput{At: "yesterday", Role: "assistant", Text: "b"},
		), func(t *testing.T, tr *model.Transcript) {
			assert.Equal(t, tr.Turns[0].At, tr.Turns[1].At)
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tr, err := model.NewTranscript(tc.input, "mac", now)
			require.NoError(t, err)
			tc.check(t, tr)
		})
	}
}

func TestNewTranscript_KeepsNewestTurns(t *testing.T) {
	var turns []model.TurnInput
	for i := 0; i < model.MaxTurns+25; i++ {
		turns = append(turns, model.TurnInput{
			At: now.Add(time.Duration(i) * time.Second).Format(time.RFC3339), Role: "user", Text: fmt.Sprintf("m%d", i),
		})
	}
	tr, err := model.NewTranscript(in(turns...), "", now)
	require.NoError(t, err)
	assert.Len(t, tr.Turns, model.MaxTurns)
	assert.Len(t, tr.TurnTimes, model.MaxTurns)
	assert.Equal(t, 25, tr.Dropped)
	assert.Equal(t, "m25", tr.Turns[0].Text)
}

func TestNewTranscript_Validation(t *testing.T) {
	_, err := model.NewTranscript(&model.TranscriptInput{Turns: []model.TurnInput{{Role: "user", Text: "x"}}}, "", now)
	assert.Error(t, err, "session_id is required")
	_, err = model.NewTranscript(&model.TranscriptInput{SessionID: strings.Repeat("s", 200), Turns: []model.TurnInput{{Role: "user", Text: "x"}}}, "", now)
	assert.Error(t, err, "session_id is too long")
	_, err = model.NewTranscript(in(), "", now)
	assert.Error(t, err, "no turns")
}

func TestInterval_CoversAndSelectTurns(t *testing.T) {
	a, b := bson.NewObjectID(), bson.NewObjectID()
	to := now.Add(10 * time.Minute)
	ivs := []model.Interval{
		{TaskID: a, From: now, To: &to},
		{TaskID: b, From: now.Add(20 * time.Minute)}, // still open
	}
	times := []time.Time{
		now.Add(-3 * time.Second),  // inside the start slack of A
		now.Add(-time.Minute),      // before A
		now.Add(5 * time.Minute),   // A
		to,                         // the release call itself: still A
		now.Add(11 * time.Minute),  // between
		now.Add(25 * time.Minute),  // B (open)
		now.Add(300 * time.Minute), // B (open, no end)
	}
	assert.Equal(t, []int{0, 2, 3}, model.SelectTurns(times, model.TaskIntervals(ivs, a)))
	assert.Equal(t, []int{5, 6}, model.SelectTurns(times, model.TaskIntervals(ivs, b)))
	assert.Empty(t, model.SelectTurns(times, nil))
}

// TestRedact_TokenShapesMatchLogmask pins the server-side redaction to the
// shapes the runner and the hook scripts mask (HERO-368), and checks that
// ordinary text survives.
func TestRedact_TokenShapesMatchLogmask(t *testing.T) {
	tail := strings.Repeat("aB3", 8)
	//nolint:gosec // fake secrets: they are the redaction test input
	secrets := map[string]string{
		"ihr plain":      "ihr_" + tail,
		"ihr dash":       "ihr_ab-cd-" + tail,
		"ihr underscore": "ihr_ab_cd_" + tail,
		"ihrn":           "ihrn_a-b_" + tail,
		"ihrr":           "ihrr_a-b_" + tail,
		"ihk":            "ihk_a-b_" + tail,
		"ihv":            "ihv_a-b_" + tail,
		"anthropic":      "sk-ant-api03-" + tail,
		"openai project": "sk-proj-ab_cd-" + tail,
		"github ghp":     "ghp_" + tail,
		"github gho":     "gho_" + tail,
		"github ghu":     "ghu_" + tail,
		"github ghs":     "ghs_" + tail,
		"github ghr":     "ghr_" + tail,
		"jwt":            "eyJhbGciOiJI.eyJzdWIiOiIx.c2lnbmF0dXJl",
	}
	for name, s := range secrets {
		t.Run(name, func(t *testing.T) {
			out := model.Redact("before " + s + " after")
			assert.Equal(t, "before "+model.Redacted+" after", out)
		})
	}
	t.Run("url userinfo", func(t *testing.T) {
		out := model.Redact("git clone https://alice:hunter2pw@example.com/repo.git")
		assert.Equal(t, "git clone https://"+model.Redacted+"@example.com/repo.git", out)
	})
	//nolint:gosec // non-secret text that must stay intact
	for name, s := range map[string]string{
		"plain":         "refactor the sk-learn adapter and ihr_ prefix docs",
		"url no secret": "see https://example.com/path:80/x@y",
		"short ihr":     "ihr_short",
		"git sha":       "commit 9e4fe69a1b2c",
	} {
		t.Run("keeps "+name, func(t *testing.T) {
			assert.Equal(t, s, model.Redact(s))
		})
	}
}
