package hookcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"time"

	"iamhero.dev/pkg/utc"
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
	// seenMaxIDs is the most that the hub takes in one request.
	seenMaxIDs = 100
)

// seenMarker is the tag the runner appends to every message it writes into
// a session: "(hero-msg:<24 hex id>)".
var seenMarker = regexp.MustCompile(`\(hero-msg:([0-9a-f]{24})\)`)

// SendSeen confirms that the model received iamhero messages. Writing a
// message into the session's socket only queues it; Claude Code records
// that as a `queue-operation` line. Once the model gets the text there is
// another line: `user` when the message started a turn, `attachment` of type
// `queued_command` when it was read during one. So the hook reads the
// transcript lines added since its last scan and reports the marker ids
// found in these two kinds. The read position is kept per session (seen_offset.go)
// and moved on only after the hub accepted all the ids (or when there were none).
// What went wrong is written to stderr, which is errorLog in the child: the next event
// tries again.
func SendSeen(ctx context.Context, cfg Config, payload []byte) {
	if err := sendSeen(ctx, cfg, payload); err != nil {
		fmt.Fprintln(os.Stderr, utc.Now().Format(time.RFC3339), "iamhero hook: confirm received messages:", err)
	}
}

func sendSeen(ctx context.Context, cfg Config, payload []byte) error {
	hook, ok := decodeObject(payload)
	if !ok {
		return nil
	}
	session, _ := hook["session_id"].(string)
	path, _ := hook["transcript_path"].(string)
	if session == "" || path == "" {
		return nil
	}
	state := offsetFile(cfg, session)
	unlock, lockErr := lockSeen(ctx, state)
	switch {
	case errors.Is(lockErr, errLocked):
		return lockErr
	case lockErr == nil:
		defer unlock()
	} // no lock can be had here: the messages are confirmed, and no position is saved
	save := func(off int64, before hash.Hash) error {
		if lockErr != nil {
			return nil // it is told already
		}
		return savePosition(state, position{off: off, sum: sumOf(before)})
	}

	f, size, err := openTranscript(path)
	if errors.Is(err, fs.ErrNotExist) {
		return lockErr // nothing was written yet
	}
	if err != nil {
		return errors.Join(lockErr, err)
	}
	defer func() { _ = f.Close() }() //nolint:errcheck // only read
	off, before, stands, err := startOffset(state, f, size)
	if err != nil {
		return errors.Join(lockErr, err)
	}
	failed := lockErr
	if lockErr != nil { // the position does not move, so one scan has to reach the newest lines
		off = max(off, size-seenMaxRead)
	}
	if !stands {
		failed = errors.Join(lockErr, save(off, before))
	}
	ids, read, err := scanLines(f, off, size)
	if err != nil {
		return errors.Join(failed, err)
	}
	if len(ids) > 0 {
		addIDs(gotFile(cfg, session), ids)
	}
	for part := range slices.Chunk(ids, seenMaxIDs) {
		body, merr := json.Marshal(map[string]any{"session_id": session, "ids": part})
		if merr != nil {
			return errors.Join(failed, merr)
		}
		if err = post(ctx, cfg, seenURLPath, body, false, seenTimeout); err != nil {
			return errors.Join(failed, err) // the position stays: the next event sends all of them again
		}
	}
	if len(read) == 0 {
		return failed
	}
	_, err = before.Write(read) // what was scanned, whatever the file has now
	return errors.Join(failed, err, save(off+int64(len(read)), before))
}

func openTranscript(path string) (f *os.File, size int64, err error) {
	f, err = os.Open(path) //nolint:gosec // the transcript Claude Code named
	if err != nil {
		return nil, 0, fmt.Errorf("open the transcript: %w", err)
	}
	st, err := f.Stat()
	if err != nil {
		return nil, 0, errors.Join(fmt.Errorf("read the size of the transcript: %w", err), f.Close())
	}
	return f, st.Size(), nil
}

// scanSeen reads whole lines from off (-1: the last seenFirstTail bytes; a
// file shorter than off was rewritten, so from 0) and returns the marker
// ids of received lines and the position after the last whole line.
func scanSeen(path string, off int64) (ids []string, next int64, ok bool) {
	f, size, err := openTranscript(path)
	if err != nil {
		return nil, 0, false
	}
	defer func() { _ = f.Close() }() //nolint:errcheck // only read
	switch {
	case off < 0:
		off = max(0, size-seenFirstTail)
	case off > size:
		off = 0
	}
	ids, read, err := scanLines(f, off, size)
	return ids, off + int64(len(read)), err == nil
}

// scanLines reads whole lines from off and returns the marker ids of received lines and what
// it has read. A line longer than one scan is stepped over: its rest is not JSON, so the next
// scan passes it.
func scanLines(transcript io.ReaderAt, off, size int64) (ids []string, read []byte, err error) {
	buf, err := io.ReadAll(io.LimitReader(io.NewSectionReader(transcript, off, size-off), seenMaxRead))
	if err != nil {
		return nil, nil, fmt.Errorf("read the transcript: %w", err)
	}
	end := bytes.LastIndexByte(buf, '\n')
	if end < 0 && len(buf) == seenMaxRead {
		return nil, buf, nil
	}
	if end < 0 {
		return nil, nil, nil // no whole line yet
	}
	seen := map[string]bool{}
	for line := range bytes.SplitSeq(buf[:end], []byte{'\n'}) {
		if !bytes.Contains(line, []byte("hero-msg:")) || !isReceivedLine(line) {
			continue
		}
		for _, m := range seenMarker.FindAllSubmatch(line, -1) {
			if id := string(m[1]); !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	return ids, buf[:end+1], nil
}

// isReceivedLine: the transcript record is a message the model received, not
// the queue entry written when the message arrived.
func isReceivedLine(line []byte) bool {
	var r struct {
		Type       string `json:"type"`
		Attachment struct {
			Type string `json:"type"`
		} `json:"attachment"`
	}
	if json.Unmarshal(line, &r) != nil {
		return false
	}
	return r.Type == "user" || (r.Type == "attachment" && r.Attachment.Type == "queued_command")
}
