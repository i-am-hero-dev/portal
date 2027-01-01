package hookcli

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	maxTurns = 4000
	// maxBody: the server refuses more than 8 MB decompressed.
	maxBody = 7 * 1024 * 1024
)

// transcriptFiles is the main file and the subagent files beside it
// (<session>/subagents/agent-*.jsonl).
func transcriptFiles(main string) []string {
	stem := strings.TrimSuffix(main, ".jsonl")
	subs, _ := filepath.Glob(filepath.Join(stem, "subagents", "agent-*.jsonl")) // only a bad pattern errors; names come back sorted
	files := make([]string, 0, 1+len(subs))
	files = append(files, main)
	return append(files, subs...)
}

// signature changes whenever a file grows or a subagent file appears.
func signature(files []string) string {
	var parts []string
	for _, f := range files {
		if st, err := os.Stat(f); err == nil {
			parts = append(parts, filepath.Base(f)+":"+strconv.FormatInt(st.Size(), 10))
		}
	}
	return strings.Join(parts, "|")
}

// buildTurns reads all files and returns their turns in time order.
func buildTurns(files []string, c caps) []map[string]any {
	turns := make([]map[string]any, 0, 256)
	for _, f := range files {
		turns = append(turns, turnsOf(readRecords(f), c)...)
	}
	sortTurns(turns)
	return turns
}

// buildBody is the request body (plain JSON), or nil when there is nothing to
// send. A huge session shrinks the field caps, then drops the oldest turns,
// instead of failing.
func buildBody(hook map[string]any, files []string, extra map[string]any) []byte {
	session, _ := hook["session_id"].(string)
	event, _ := hook["hook_event_name"].(string)
	// Usage is sent whole, never cut with the turns: the token count of a
	// task must not depend on how much of the text fitted in the body.
	usage, usageDropped := buildUsage(files)
	for _, c := range []caps{capsFull, capsMedium, capsSmall} {
		turns := buildTurns(files, c)
		dropped := 0
		if len(turns) > maxTurns {
			dropped = len(turns) - maxTurns
			turns = turns[dropped:]
		}
		for {
			m := map[string]any{"session_id": session, "event": event, "dropped_turns": dropped, "turns": turns, "usage": usage, "usage_dropped": usageDropped}
			for k, v := range extra {
				m[k] = v
			}
			body, err := marshalNoEscape(m)
			if err != nil {
				return nil
			}
			if len(body) <= maxBody || len(turns) <= 1 {
				if len(body) > maxBody {
					break // still too big with these caps: try smaller ones
				}
				if len(turns) == 0 {
					return nil
				}
				return body
			}
			cut := len(turns) / 4 // still too big: drop the oldest quarter
			if cut == 0 {
				cut = 1
			}
			dropped += cut
			turns = turns[cut:]
		}
	}
	return nil
}

// gzipBytes compresses b.
func gzipBytes(b []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(b); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
