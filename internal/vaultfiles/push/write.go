package push

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"go.uber.org/zap"
)

const (
	trashDir   = ".trash"
	trashStamp = "20060102T150405Z"
)

// openTarget opens the mirror folder as an os.Root, so nothing a request
// names can reach outside it. The folder is created on first use.
func (r *Receiver) openTarget(target string) (*os.Root, error) {
	vault, err := os.OpenRoot(r.Root)
	if err != nil {
		return nil, fmt.Errorf("open vault: %w", err)
	}
	defer func() { _ = vault.Close() }()
	if err = vault.Mkdir(target, 0o750); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, fmt.Errorf("create target folder: %w", err)
	}
	if st, err := vault.Lstat(target); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("target %q is not a plain folder", target)
	}
	return vault.OpenRoot(target)
}

// hasLink: any part of p is a symlink. Mirrors never contain links (the
// source does not send them), so one found here was put there by someone
// else and is not written through.
func hasLink(root *os.Root, p string) bool {
	parts := strings.Split(p, "/")
	for i := range parts {
		st, err := root.Lstat(strings.Join(parts[:i+1], "/"))
		if err != nil {
			return false
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

// put stores one file: the bytes go to a temp file in the same folder, are
// hashed and synced, and only then renamed over the old file, so a reader
// sees the old file or the new one, never half of one.
func (r *Receiver) put(w http.ResponseWriter, req *http.Request, target string) {
	p := req.PathValue("path")
	want := strings.ToLower(req.Header.Get("X-Content-SHA256"))
	if err := guardPath(p); err != nil || len(want) != 64 {
		http.Error(w, "bad path or missing X-Content-SHA256", http.StatusBadRequest)
		return
	}
	if req.ContentLength < 0 {
		http.Error(w, "Content-Length is required", http.StatusLengthRequired)
		return
	}
	if req.ContentLength > DefaultMaxFileBytes {
		http.Error(w, "file is larger than the limit", http.StatusRequestEntityTooLarge)
		return
	}
	root, err := r.openTarget(target)
	if err != nil {
		r.fail(w, "open target", target, err)
		return
	}
	defer func() { _ = root.Close() }()
	if hasLink(root, p) {
		http.Error(w, "path goes through a symbolic link", http.StatusConflict)
		return
	}
	if st, serr := root.Lstat(p); serr == nil && !st.Mode().IsRegular() {
		http.Error(w, "a folder or special file is in the way", http.StatusConflict)
		return
	}
	if used := dirSize(root); used+req.ContentLength > r.maxMirror() {
		http.Error(w, "mirror is over its size limit", http.StatusInsufficientStorage)
		return
	}
	if dir := path.Dir(p); dir != "." {
		if err = root.MkdirAll(dir, 0o750); err != nil {
			http.Error(w, "cannot create the folder: "+dir, http.StatusConflict)
			return
		}
	}
	size, status, err := writeVerified(root, p, want, http.MaxBytesReader(w, req.Body, DefaultMaxFileBytes))
	if err != nil {
		if status == http.StatusInternalServerError {
			r.fail(w, "write", target, err)
			return
		}
		http.Error(w, err.Error(), status)
		return
	}
	r.Log.Info("push write", zap.String("target", target), zap.String("path", p), zap.Int64("size", size), zap.String("sha256", want))
	w.WriteHeader(http.StatusNoContent)
}

// writeVerified writes body to a temp file next to p, checks its hash,
// syncs and renames it into place. The status says what a failure means to
// the sender: 422 for bytes that do not match their hash.
func writeVerified(root *os.Root, p, want string, body io.Reader) (size int64, status int, err error) {
	tmp := path.Join(path.Dir(p), ".push-"+rand.Text()+".tmp")
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return 0, http.StatusInternalServerError, fmt.Errorf("create temp file: %w", err)
	}
	cleanup := func() { _ = root.Remove(tmp) } //nolint:errcheck // best effort: a leftover dot file is skipped and harmless
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), body)
	if err != nil {
		_ = f.Close() //nolint:errcheck // the copy error is the one to report
		cleanup()
		return 0, http.StatusBadRequest, fmt.Errorf("read body: %w", err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		_ = f.Close() //nolint:errcheck // the mismatch is the one to report
		cleanup()
		return 0, http.StatusUnprocessableEntity, errors.New("content does not match X-Content-SHA256")
	}
	if err = f.Sync(); err != nil {
		_ = f.Close() //nolint:errcheck // the sync error is the one to report
		cleanup()
		return 0, http.StatusInternalServerError, fmt.Errorf("sync: %w", err)
	}
	if err = f.Close(); err != nil {
		cleanup()
		return 0, http.StatusInternalServerError, fmt.Errorf("close: %w", err)
	}
	if err = root.Rename(tmp, p); err != nil {
		cleanup()
		return 0, http.StatusInternalServerError, fmt.Errorf("rename into place: %w", err)
	}
	return n, 0, nil
}

// remove takes a file out of the mirror by moving it to .trash/<time>/ in
// the same folder: a wrong rm on the source must not wipe the only copy at
// once. Deleting a file that is already gone succeeds, so a retry is safe.
func (r *Receiver) remove(w http.ResponseWriter, req *http.Request, target string) {
	p := req.PathValue("path")
	if err := guardPath(p); err != nil {
		http.Error(w, "bad path", http.StatusBadRequest)
		return
	}
	root, err := r.openTarget(target)
	if err != nil {
		r.fail(w, "open target", target, err)
		return
	}
	defer func() { _ = root.Close() }()
	if hasLink(root, p) {
		http.Error(w, "path goes through a symbolic link", http.StatusConflict)
		return
	}
	st, err := root.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil || !st.Mode().IsRegular() {
		http.Error(w, "not a regular file", http.StatusConflict)
		return
	}
	dest := path.Join(trashDir, r.now().UTC().Format(trashStamp), p)
	if err = root.MkdirAll(path.Dir(dest), 0o750); err == nil {
		err = root.Rename(p, dest)
	}
	if err != nil {
		r.fail(w, "move to trash", target, err)
		return
	}
	r.Log.Info("push delete", zap.String("target", target), zap.String("path", p))
	w.WriteHeader(http.StatusNoContent)
}

// purgeTrash removes trash folders older than trashKeep. The folder name is
// the time of the delete; a name that does not parse is left alone.
func (r *Receiver) purgeTrash(target string) {
	root, err := r.openTarget(target)
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	ents, err := fs.ReadDir(root.FS(), trashDir)
	if err != nil {
		return
	}
	for _, e := range ents {
		t, perr := time.Parse(trashStamp, e.Name())
		if perr != nil || r.now().Sub(t) < trashKeep {
			continue
		}
		if rerr := root.RemoveAll(path.Join(trashDir, e.Name())); rerr != nil {
			r.Log.Warn("purge push trash", zap.String("target", target), zap.String("dir", e.Name()), zap.Error(rerr))
		}
	}
}

// dirSize adds up the sizes of the regular files in a mirror, trash
// included: the limit is on disk use, not on the visible files.
func dirSize(root *os.Root) int64 {
	var total int64
	_ = fs.WalkDir(root.FS(), ".", func(_ string, d fs.DirEntry, err error) error { //nolint:errcheck // an unreadable entry just counts as 0
		if err != nil || !d.Type().IsRegular() {
			return nil //nolint:nilerr // see above
		}
		if info, ierr := d.Info(); ierr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

func (r *Receiver) fail(w http.ResponseWriter, what, target string, err error) {
	r.Log.Error("push "+what, zap.String("target", target), zap.Error(err))
	http.Error(w, what+" failed", http.StatusInternalServerError)
}
