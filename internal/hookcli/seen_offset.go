package hookcli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// seenLockWait is how long a child waits for another one of its session.
const seenLockWait = 15 * time.Second

var errLocked = errors.New("another process has the lock")

// position is how far the transcript of a session was read. What is before it was confirmed,
// or was there before the first scan. sum is the hash of all the text before it, by which a
// transcript that was changed since is known; "": a version without it saved the position.
type position struct {
	off int64
	sum string
}

func offsetFile(cfg Config, session string) string {
	return filepath.Join(cfg.StateDir, "iamhero-seen-"+safeName(session)+".off")
}

// lockSeen lets one child of the session at a time scan, post and save. Without that a
// child could save a position that it took from what another one has changed since.
func lockSeen(ctx context.Context, state string) (unlock func(), err error) {
	f, err := os.OpenFile(state+".lock", os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // our own state file
	if err != nil {
		return nil, fmt.Errorf("open the lock of the read position: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, seenLockWait)
	defer cancel()
	for {
		if err = tryLock(f); err == nil {
			return func() { _ = f.Close() }, nil //nolint:errcheck // nothing was written to it
		}
		if !errors.Is(err, errLocked) {
			return nil, errors.Join(fmt.Errorf("lock the read position: %w", err), f.Close())
		}
		select {
		case <-ctx.Done():
			return nil, errors.Join(fmt.Errorf("wait for the read position: %w", errLocked), f.Close())
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// readPosition is the saved position; false when there is none. A file that is there and
// cannot be read is an error: taken for none, the messages behind its position would be lost.
func readPosition(state string) (p position, ok bool, err error) {
	b, err := os.ReadFile(state) //nolint:gosec // our own state file
	if errors.Is(err, fs.ErrNotExist) {
		return position{}, false, nil
	}
	if err != nil {
		return position{}, false, fmt.Errorf("read the read position: %w", err)
	}
	off, sum, _ := strings.Cut(strings.TrimSpace(string(b)), " ")
	n, err := strconv.ParseInt(off, 10, 64)
	if err != nil || n < 0 {
		return position{}, false, nil // an older version left it empty
	}
	return position{off: n, sum: sum}, true, nil
}

// readOffset is the saved position alone, -1 when none can be read.
func readOffset(state string) int64 {
	p, ok, err := readPosition(state)
	if err != nil || !ok {
		return -1
	}
	return p.off
}

// startOffset is where the next scan of the open transcript begins, with the hash of the text
// before it. stands: the saved position is this one. Else the start has to be saved before
// anything is sent, so that a failed post is repeated from there. The first scan of a
// session reads the last seenFirstTail bytes. A transcript that was changed is read from 0.
func startOffset(state string, transcript io.ReaderAt, size int64) (off int64, before hash.Hash, stands bool, err error) {
	p, ok, err := readPosition(state)
	if err != nil {
		return 0, nil, false, err
	}
	switch {
	case !ok:
		off = max(0, size-seenFirstTail)
	case p.sum == "" || p.off > size: // nothing tells that the text is the same, or it is another
		off = 0
	default:
		off = p.off
	}
	before = sha256.New()
	if _, err = io.Copy(before, io.NewSectionReader(transcript, 0, off)); err != nil {
		return 0, nil, false, fmt.Errorf("read the transcript before the scan: %w", err)
	}
	if ok && p.sum != "" && off == p.off {
		if sumOf(before) == p.sum {
			return off, before, true, nil
		}
		return 0, sha256.New(), false, nil
	}
	return off, before, false, nil
}

func sumOf(h hash.Hash) string { return hex.EncodeToString(h.Sum(nil)) }

// savePosition replaces the position in one step; only who has the lock may call it. The Stop check reads it without the lock and
// gets the old or the new one.
func savePosition(state string, p position) error {
	f, err := os.CreateTemp(filepath.Dir(state), filepath.Base(state)+".*")
	if err != nil {
		return fmt.Errorf("save the read position: %w", err)
	}
	_, err = f.WriteString(strings.TrimSpace(strconv.FormatInt(p.off, 10) + " " + p.sum))
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), state)
	}
	if err != nil {
		return fmt.Errorf("save the read position: %w", errors.Join(err, os.Remove(f.Name())))
	}
	return nil
}
