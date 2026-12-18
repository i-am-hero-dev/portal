package hookcli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	seenURLPath = "/api/v1/agent-messages/seen"
	seenTimeout = 5 * time.Second
	// seenFirstTail: on the first scan of a session only the last part of
	// its transcript is read; older markers were confirmed before or are
	// too old to matter.
	seenFirstTail = 1 << 20
	// seenMaxRead bounds one scan; the rest is read on the next event.
	seenMaxRead = 8 << 20
	seenMaxIDs  = 100
)

// seenMarker is the tag the runner appends to every message it writes into
// a session: "(hero-msg:<24 hex id>)".
var seenMarker = regexp.MustCompile(`\(hero-msg:([0-9a-f]{24})\)`)

// SendSeen confirms that the model received iamhero messages. Writing a
// message into the session's socket only queues it; Claude Code records
// that as a `queue-operation` line and, once the model gets the text, as a
// `user` line of the transcript. So the hook reads the transcript lines
// added since its last scan and reports the marker ids found in `user`
// lines. The read position is kept per session and moved on only after the
// hub accepted the ids (or when there were none).
func SendSeen(ctx context.Context, cfg Config, payload []byte) {
	hook, ok := decodeObject(payload)
	if !ok {
		return
	}
	session, _ := hook["session_id"].(string)
	path, _ := hook["transcript_path"].(string)
	if session == "" || path == "" {
		return
	}
	state := filepath.Join(cfg.StateDir, "iamhero-seen-"+safeName(session)+".off")
	ids, next, ok := scanSeen(path, readOffset(state))
	if !ok {
		return
	}
	if len(ids) > 0 {
		body, err := json.Marshal(map[string]any{"session_id": session, "ids": ids})
		if err != nil || post(ctx, cfg, seenURLPath, body, false, seenTimeout) != nil {
			return // keep the old position: the next event tries again
		}
	}
	_ = os.WriteFile(state, []byte(strconv.FormatInt(next, 10)), 0o600) // a lost position only rescans
}

// readOffset is the saved position, -1 when there is none.
func readOffset(path string) int64 {
	b, err := os.ReadFile(path) //nolint:gosec // our own state file
	if err != nil {
		return -1
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if err != nil || n < 0 {
		return -1
	}
	return n
}

// scanSeen reads whole lines from off (-1: the last seenFirstTail bytes; a
// file shorter than off was rewritten, so from 0) and returns the marker
// ids of `user` lines and the position after the last whole line.
func scanSeen(path string, off int64) (ids []string, next int64, ok bool) {
	f, err := os.Open(path) //nolint:gosec // the transcript Claude Code named
	if err != nil {
		return nil, 0, false
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return nil, 0, false
	}
	size := st.Size()
	switch {
	case off < 0:
		off = max(0, size-seenFirstTail)
	case off > size:
		off = 0
	}
	buf, err := io.ReadAll(io.LimitReader(io.NewSectionReader(f, off, size-off), seenMaxRead))
	if err != nil {
		return nil, 0, false
	}
	end := bytes.LastIndexByte(buf, '\n')
	if end < 0 {
		return nil, off, true // no whole line yet
	}
	seen := map[string]bool{}
	for line := range bytes.SplitSeq(buf[:end], []byte{'\n'}) {
		if !bytes.Contains(line, []byte("hero-msg:")) || !isUserLine(line) {
			continue
		}
		for _, m := range seenMarker.FindAllSubmatch(line, -1) {
			if id := string(m[1]); !seen[id] && len(ids) < seenMaxIDs {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	return ids, off + int64(end) + 1, true
}

// isUserLine: the transcript record is a message the model received, not
// the queue entry written when the message arrived.
func isUserLine(line []byte) bool {
	var r struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(line, &r) == nil && r.Type == "user"
}
