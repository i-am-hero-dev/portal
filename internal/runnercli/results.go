package runnercli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"iamhero.dev/internal/runner/proto"
)

// maxResultBytes is what is read of one result file: one byte over the
// hub's 5 MB limit, so the hub can say "too big" without the runner
// reading a huge file.
const maxResultBytes = 5<<20 + 1

// maxResultDepth is how many folders deep a result file may be.
const maxResultDepth = 3

// uploadNames gives every file the name it is sent under. Files are sent by
// base name, so a/report.md and b/report.md would both be "report.md"; the
// later ones keep their folder in the name (b-report.md), and a number is
// added if even that is taken. files must be sorted, as
// resultFiles returns them, so the same tree always gets the same names.
func uploadNames(files []string) []string {
	used := make(map[string]bool, len(files))
	out := make([]string, len(files))
	for i, rel := range files {
		name := filepath.Base(rel)
		if used[name] {
			name = strings.ReplaceAll(rel, string(filepath.Separator), "-")
		}
		for n := 2; used[name]; n++ {
			ext := filepath.Ext(name)
			name = strings.TrimSuffix(name, ext) + "-" + strconv.Itoa(n) + ext
		}
		used[name] = true
		out[i] = name
	}
	return out
}

// resultFiles lists the files an agent left in a scratch folder, as paths
// relative to dir: regular files, at most 3 folders deep, no hidden files
// or folders, sorted by path. An unreadable folder is skipped, not fatal.
func resultFiles(dir string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p != dir && d != nil && d.IsDir() {
				return filepath.SkipDir // e.g. chmod 000: skip it, keep the rest
			}
			if p == dir {
				return err
			}
			return nil
		}
		rel, rerr := filepath.Rel(dir, p)
		if rerr != nil || rel == "." {
			return rerr
		}
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			// rel is a folder: "a/b/c" holds files three folders deep, so
			// only a fourth level ("a/b/c/d", 3 separators) is skipped.
			if strings.Count(rel, string(filepath.Separator)) >= maxResultDepth {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() {
			out = append(out, rel)
		}
		return nil
	})
	return out, err
}

// Uploader sends one result file of a run to the hub.
type Uploader interface {
	AttachFile(ctx context.Context, runID, name string, data []byte) error
}

// maxResultTries is how many files a run tries to upload: the hub keeps 10
// and records some refusals; a folder of thousands (node_modules) must not
// hold the cleanup up or flood the hub.
const maxResultTries = 30

// uploadResults sends the scratch folder's files to the hub, which
// attaches them to the task or records why not. Files are read
// through an os.Root of the folder, so a path that leaves it (a symlink to
// a file of the host) is refused even if it changed after the listing. It
// returns the errors worth logging; refusals the hub recorded are not.
func uploadResults(ctx context.Context, hub Uploader, runID, dir string) []error {
	files, err := resultFiles(dir)
	if err != nil {
		return []error{fmt.Errorf("list result files: %w", err)}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return []error{fmt.Errorf("open result folder: %w", err)}
	}
	defer root.Close() //nolint:errcheck // read-only
	names := uploadNames(files)
	var errs []error
	for i, rel := range files {
		if i == maxResultTries {
			errs = append(errs, fmt.Errorf("%d result files: only the first %d were tried", len(files), maxResultTries))
			break
		}
		data, rerr := readHead(root, rel, maxResultBytes)
		if rerr != nil {
			errs = append(errs, rerr)
			continue
		}
		var he *HubError
		// 422 = refused and recorded by the hub; anything else is worth a log line.
		if uerr := hub.AttachFile(ctx, runID, names[i], data); uerr != nil && (!errors.As(uerr, &he) || he.Status != http.StatusUnprocessableEntity) {
			errs = append(errs, fmt.Errorf("attach %s: %w", names[i], uerr))
		}
	}
	return errs
}

// readHead reads at most n bytes of a regular file inside root.
func readHead(root *os.Root, rel string, n int64) ([]byte, error) {
	// O_NONBLOCK: a named pipe that an agent left there would hold a plain open for good.
	f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", rel, err)
	}
	defer f.Close() //nolint:errcheck // read-only
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", rel)
	}
	return io.ReadAll(io.LimitReader(f, n))
}

// AttachFile posts one result file (raw bytes) to the hub.
func (c *Client) AttachFile(ctx context.Context, runID, name string, data []byte) error {
	if c.directUploads.Load() {
		return c.attachDirect(ctx, fmt.Sprintf(proto.PathFileFmt, url.PathEscape(runID)), name, data)
	}
	path := fmt.Sprintf(proto.PathFileFmt, url.PathEscape(runID))
	ctx, sent, err := c.pause.admit(ctx, path, false)
	if err != nil {
		return err
	}
	defer sent()
	u := c.hub + path + "?name=" + url.QueryEscape(name)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("request: %w", err)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	setLeaseHeader(req)
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("call hub: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck // read-only body
	if staleResponse(resp) {
		return ErrStaleEpoch
	}
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096)) //nolint:errcheck // best effort message
	if resp.StatusCode >= 300 {
		return &HubError{Path: proto.PathFileFmt, Status: resp.StatusCode, Message: strings.TrimSpace(string(msg)), RetryAfter: resp.Header.Get("Retry-After")}
	}
	return nil
}
