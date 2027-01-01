package hookcli

import (
	"encoding/json"
	"maps"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// answer is one assistant record as Claude Code writes it: one per content
// block, each copy with the message id and usage of the whole answer. It goes
// through JSON and decodeObject, so numbers arrive as the hook really sees them.
func answer(t *testing.T, ts, id, model string, usage map[string]any, extra map[string]any) map[string]any {
	t.Helper()
	r := map[string]any{"type": "assistant", "timestamp": ts, "message": map[string]any{
		"id": id, "role": "assistant", "model": model, "usage": usage,
		"content": []any{map[string]any{"type": "text", "text": "secret answer text"}},
	}}
	maps.Copy(r, extra)
	line, err := json.Marshal(r)
	require.NoError(t, err)
	o, ok := decodeObject(line)
	require.True(t, ok)
	return o
}

func TestUsageOf(t *testing.T) {
	full := map[string]any{
		"input_tokens": int64(3), "output_tokens": int64(120), "cache_read_input_tokens": int64(5000),
		"cache_creation_input_tokens": int64(700),
		"cache_creation":              map[string]any{"ephemeral_5m_input_tokens": int64(200), "ephemeral_1h_input_tokens": int64(500)},
	}
	t.Run("repeated records of one message are counted once", func(t *testing.T) {
		got := usageOf([]map[string]any{
			answer(t, "2026-01-01T10:00:00Z", "msg_1", "claude-opus-5-5", full, nil),
			answer(t, "2026-01-01T10:00:01Z", "msg_1", "claude-opus-5-5", full, nil),
			answer(t, "2026-01-01T10:00:02Z", "msg_1", "claude-opus-5-5", full, nil),
			answer(t, "2026-01-01T10:00:05Z", "msg_2", "claude-haiku-5-5", map[string]any{"output_tokens": int64(9), "speed": "fast"},
				map[string]any{"isSidechain": true}),
		})
		require.Len(t, got, 2)
		assert.Equal(t, "claude-opus-5-5", got[0]["model"])
		assert.Equal(t, int64(3), got[0]["in"])
		assert.Equal(t, int64(120), got[0]["out"])
		assert.Equal(t, int64(5000), got[0]["cache_read"])
		assert.Equal(t, int64(200), got[0]["cache_5m"])
		assert.Equal(t, int64(500), got[0]["cache_1h"])
		assert.Equal(t, true, got[1]["sidechain"])
		assert.Equal(t, true, got[1]["fast"])
	})
	t.Run("only numbers leave the machine", func(t *testing.T) {
		b, err := json.Marshal(usageOf([]map[string]any{answer(t, "2026-01-01T10:00:00Z", "msg_1", "m", full, nil)}))
		require.NoError(t, err)
		assert.NotContains(t, string(b), "secret answer text")
	})
	t.Run("no split of cache writes counts them as 5 minute writes", func(t *testing.T) {
		got := usageOf([]map[string]any{answer(t, "2026-01-01T10:00:00Z", "msg_1", "m",
			map[string]any{"cache_creation_input_tokens": int64(70)}, nil)})
		require.Len(t, got, 1)
		assert.Equal(t, int64(70), got[0]["cache_5m"])
		assert.Equal(t, int64(0), got[0]["cache_1h"])
	})
	t.Run("records without usage id or real model are skipped", func(t *testing.T) {
		got := usageOf([]map[string]any{
			answer(t, "2026-01-01T10:00:00Z", "", "m", full, nil),
			answer(t, "2026-01-01T10:00:00Z", "msg_1", "<synthetic>", full, nil),
			answer(t, "2026-01-01T10:00:00Z", "msg_2", "m", nil, nil),
			rec("user", "2026-01-01T10:00:00Z", "hi", nil),
		})
		assert.Empty(t, got)
	})
}
