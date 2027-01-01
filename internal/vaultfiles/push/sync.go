package push

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"

	"go.uber.org/zap"
)

// Syncer makes the host's folder equal to the source folder. It is the whole
// "mirror" idea in one pass: scan, ask the host what differs, send that. A
// pass changes nothing the next pass would undo, so it is safe to run again
// at any time, after a failure or on a timer.
type Syncer struct {
	Dir    string // the source folder
	Filter Filter
	Client *Client
	Log    *zap.Logger
}

// Result counts what one pass did.
type Result struct {
	Uploaded int
	Deleted  int
	Skipped  []Skip
	Failed   []string // paths that could not be sent; the next pass tries them again
}

// Once runs one full pass. A file that cannot be read or sent is recorded in
// Result.Failed and does not stop the others; a failed manifest or a refused
// token ends the pass with an error.
func (s *Syncer) Once(ctx context.Context) (Result, error) {
	local, skipped, err := Scan(s.Dir, s.Filter)
	if err != nil {
		return Result{}, fmt.Errorf("scan: %w", err)
	}
	res := Result{Skipped: skipped}
	plan, err := s.Client.Manifest(ctx, local)
	if err != nil {
		return res, err
	}
	root, err := os.OpenRoot(s.Dir)
	if err != nil {
		return res, fmt.Errorf("open source folder: %w", err)
	}
	defer func() { _ = root.Close() }()
	for _, rel := range plan.Upload {
		if err = ctx.Err(); err != nil {
			return res, err
		}
		if err = s.upload(ctx, root, rel); err != nil {
			if fatal(err) {
				return res, err
			}
			s.Log.Warn("push upload failed", zap.String("path", rel), zap.Error(err))
			res.Failed = append(res.Failed, rel)
			continue
		}
		res.Uploaded++
	}
	for _, rel := range plan.Delete {
		if err = ctx.Err(); err != nil {
			return res, err
		}
		if err = s.Client.Delete(ctx, rel); err != nil {
			if fatal(err) {
				return res, err
			}
			s.Log.Warn("push delete failed", zap.String("path", rel), zap.Error(err))
			res.Failed = append(res.Failed, rel)
			continue
		}
		res.Deleted++
	}
	return res, nil
}

// upload reads the file now and sends exactly those bytes with their own
// hash: a file edited since the scan is sent as it is at this moment, and the
// next pass sees the newer state.
func (s *Syncer) upload(ctx context.Context, root *os.Root, rel string) error {
	f, err := root.Open(rel)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return errors.New("not a regular file any more")
	}
	limit := s.Filter.MaxFileBytes
	if limit <= 0 {
		limit = DefaultMaxFileBytes
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return fmt.Errorf("read: %w", err)
	}
	if int64(len(data)) > limit {
		return errors.New("grew past the size limit")
	}
	return s.Client.Put(ctx, rel, data)
}

// fatal: an error that going on with the other files cannot fix: the host
// is unreachable, the token is refused, the mirror is full, or the host is
// failing. A refusal about one file (its name, its hash) is not fatal.
func fatal(err error) bool {
	if errors.Is(err, ErrUnreachable) {
		return true
	}
	var se *StatusError
	if !errors.As(err, &se) {
		return false
	}
	switch se.Code {
	case http.StatusUnauthorized, http.StatusInsufficientStorage, http.StatusTooManyRequests:
		return true
	}
	return se.Code >= 500
}
