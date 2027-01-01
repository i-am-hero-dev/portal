package hookcli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A stop comes before the child of this turn read the transcript: the hook reads what is new
// in it by itself, and leaves the position to the child.
func TestCheckTaken_TheChildIsLate(t *testing.T) {
	output := func(size int) string {
		return `{"type":"user","message":{"content":"` + strings.Repeat("x", size) + `"}}`
	}
	long := output(seenFirstTail + 10)
	var older strings.Builder
	for i := range seenMaxIDs + 1 {
		fmt.Fprintf(&older, "{\"type\":\"user\",\"message\":{\"content\":\"(hero-msg:%024x)\"}}\n", i)
	}
	for name, tc := range map[string]struct {
		before, after  []string
		noPos, isNoted bool
	}{
		"more than the end of the transcript": {after: []string{long}},
		"more than one scan reads":            {after: strings.Split(strings.Repeat(long+"\n", 9)+walChat, "\n")},
		"a line longer than one scan":         {before: []string{output(seenMaxRead + 10)}, after: []string{long}},
		"more ids than one request takes":     {before: strings.Split(strings.TrimSpace(older.String()), "\n"), after: []string{long}},
		"no position was saved":               {after: []string{long}, noPos: true},
		"noted, the position is not saved":    {after: []string{long}, isNoted: true},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, _ := flightHub(t, nil)
			tr := filepath.Join(t.TempDir(), "t.jsonl")
			payload, err := json.Marshal(map[string]any{"hook_event_name": "Stop", "session_id": "sess-1", "transcript_path": tr})
			require.NoError(t, err)
			writeLines(t, tr, walChat)
			if !tc.noPos {
				SendSeen(context.Background(), cfg, payload)
				require.Positive(t, readOffset(offsetFile(cfg, "sess-1")))
			}
			writeLines(t, tr, slices.Concat(tc.before, []string{gotMessage}, tc.after)...)
			if tc.isNoted {
				addIDs(gotFile(cfg, "sess-1"), []string{idA})
			}
			pos := readOffset(offsetFile(cfg, "sess-1"))

			require.NotNil(t, checkTaken(context.Background(), cfg, payload))
			assert.Equal(t, pos, readOffset(offsetFile(cfg, "sess-1")))
			SendSeen(context.Background(), cfg, payload)
			assert.Nil(t, checkTaken(context.Background(), cfg, payload), "said once")
		})
	}
}

// Without a position the child reads only the end and passes over the message. The stop that
// found it while the session was busy keeps it for a later one.
func TestCheckTaken_ALaterStopStillKnowsIt(t *testing.T) {
	busy := true
	cfg, _ := flightHub(t, func(_, a map[string]any) { a["session_busy"] = busy })
	payload := walStop(t, nil, gotMessage, `{"type":"user","message":{"content":"`+strings.Repeat("x", seenFirstTail+10)+`"}}`)
	require.Nil(t, checkTaken(context.Background(), cfg, payload))
	SendSeen(context.Background(), cfg, payload)
	busy = false
	assert.NotNil(t, checkTaken(context.Background(), cfg, payload))
	assert.Nil(t, checkTaken(context.Background(), cfg, payload), "said once")
}

func TestUnreadIDs(t *testing.T) {
	tr := filepath.Join(t.TempDir(), "t.jsonl")
	assert.Empty(t, unreadIDs(tr, 0), "no file")
	require.NoError(t, os.WriteFile(tr, nil, 0o600))
	assert.Empty(t, unreadIDs(tr, 0), "empty")

	first, last := `{"type":"user","message":"(hero-msg:`+idA+`)"}`, `{"type":"user","message":"(hero-msg:`+idB+`)"}`
	writeLines(t, tr, first, strings.Repeat("x", 2*seenFirstTail), last)
	size := int64(len(first) + 1 + 2*seenFirstTail + 1 + len(last) + 1)
	for name, tc := range map[string]struct {
		off  int64
		want []string
	}{
		"none":            {-1, []string{idA, idB}},
		"start":           {0, []string{idA, idB}},
		"inside a line":   {1, []string{idB}},
		"after the first": {int64(len(first)) + 1, []string{idB}},
		"all of it read":  {size, []string{idB}},
		"written anew":    {size + 1, []string{idA, idB}},
	} {
		assert.Equal(t, tc.want, unreadIDs(tr, tc.off), name)
	}
	require.NoError(t, os.Truncate(tr, size+pendingMaxRead)) // a hole: more than a stop reads
	assert.Empty(t, unreadIDs(tr, 0), "too far back")
}
