// Package push mirrors a folder of a second machine to the vault host, one
// way: the source machine is the only writer, the vault host keeps the single
// copy everybody reads. This file is the pure part: scan a folder into a
// manifest and compare two manifests. Nothing here touches the network.
package push

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"

	"iamhero.dev/pkg/vaultlink"
)

// Entry is one file of a mirror. The content hash decides whether a file
// differs; size is kept for quotas and for the receiving side's checks.
// Modification times are deliberately not compared: a copy with a new mtime
// but the same bytes needs no upload.
type Entry struct {
	Path   string `json:"path"` // slash-separated, relative to the mirrored folder
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"` // lowercase hex
}

// Manifest maps a relative path to its entry.
type Manifest map[string]Entry

// Filter limits what leaves the machine. It is applied before anything is
// read for upload, so a refused file never leaves the laptop.
type Filter struct {
	// Include lists the folders (or single files) to push, relative to the
	// source folder. Nothing is pushed by default: an empty list is an error,
	// because the files of a work machine must be named on purpose.
	Include []string
	// Exclude holds path.Match patterns, tried against the whole relative
	// path and against the file or folder name.
	Exclude []string
	// MaxFileBytes skips bigger files; 0 means DefaultMaxFileBytes.
	MaxFileBytes int64
	// Everything lifts the include requirement: the whole folder is scanned.
	// Only the receiving side uses it, to read back what it holds; the
	// sending side always names its folders.
	Everything bool
}

// DefaultMaxFileBytes is the per-file cap: whole-file copies are meant for
// notes, not for media libraries.
const DefaultMaxFileBytes = 50 << 20

// Skip records a file that was left out and why, so the owner can see what
// the mirror does not contain.
type Skip struct {
	Path   string
	Reason string
}

// Scan walks dir and returns the manifest of the files the filter lets
// through, plus what it left out. Symbolic links are neither followed nor
// sent, dot folders and the names vaultlink.CleanPath denies (.env*, .git,
// sync internals) are never sent, and the walk goes through os.Root so
// nothing outside dir is read.
func Scan(dir string, f Filter) (Manifest, []Skip, error) {
	inc := []string{"."}
	if !f.Everything {
		var err error
		if inc, err = cleanInclude(f.Include); err != nil {
			return nil, nil, err
		}
	}
	limit := f.MaxFileBytes
	if limit <= 0 {
		limit = DefaultMaxFileBytes
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, nil, fmt.Errorf("open source folder: %w", err)
	}
	defer func() { _ = root.Close() }()

	m := Manifest{}
	var skipped []Skip
	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return fmt.Errorf("walk %s: %w", p, werr)
		}
		if p == "." {
			return nil
		}
		if d.IsDir() {
			return dirDecision(p, inc, f.Exclude)
		}
		if reason := fileRefusal(p, d, inc, f.Exclude); reason != "" {
			if reason != "outside the include list" {
				skipped = append(skipped, Skip{Path: p, Reason: reason})
			}
			return nil
		}
		e, herr := hashFile(root, p)
		if herr != nil {
			return herr
		}
		if e.Size > limit {
			skipped = append(skipped, Skip{Path: p, Reason: fmt.Sprintf("larger than %d bytes", limit)})
			return nil
		}
		m[p] = e
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return m, skipped, nil
}

// cleanInclude validates the include list: not empty, every item a relative
// path without "." or ".." segments.
func cleanInclude(list []string) ([]string, error) {
	if len(list) == 0 {
		return nil, fmt.Errorf("nothing to push: name at least one folder with --include")
	}
	out := make([]string, 0, len(list))
	for _, raw := range list {
		p := strings.Trim(path.Clean(strings.TrimSpace(raw)), "/")
		if p == "" || p == "." || p == ".." || strings.HasPrefix(p, "../") || strings.ContainsAny(p, "\\\x00") {
			return nil, fmt.Errorf("include %q is not a folder inside the source", raw)
		}
		out = append(out, p)
	}
	return out, nil
}

// inList: p is one of the include items or lies below one.
func inList(p string, inc []string) bool {
	for _, i := range inc {
		if i == "." || p == i || strings.HasPrefix(p, i+"/") {
			return true
		}
	}
	return false
}

// onTheWay: p is a folder above an include item, so the walk must enter it.
func onTheWay(p string, inc []string) bool {
	for _, i := range inc {
		if strings.HasPrefix(i, p+"/") {
			return true
		}
	}
	return false
}

// dirDecision decides whether the walk enters a folder.
func dirDecision(p string, inc, exclude []string) error {
	if strings.HasPrefix(path.Base(p), ".") || excluded(p, exclude) {
		return fs.SkipDir
	}
	if !inList(p, inc) && !onTheWay(p, inc) {
		return fs.SkipDir
	}
	return nil
}

// fileRefusal says why a file is not sent, "" when it is.
func fileRefusal(p string, d fs.DirEntry, inc, exclude []string) string {
	switch {
	case !inList(p, inc):
		return "outside the include list"
	case d.Type()&fs.ModeSymlink != 0:
		return "symbolic link"
	case !d.Type().IsRegular():
		return "not a regular file"
	case excluded(p, exclude):
		return "excluded by a pattern"
	}
	if _, err := vaultlink.CleanPath(p); err != nil {
		return "name is never served or pushed"
	}
	// Hidden files (.DS_Store, editor droppings, the host's own temp files)
	// are not notes.
	if strings.HasPrefix(path.Base(p), ".") {
		return "hidden file"
	}
	return ""
}

func excluded(p string, patterns []string) bool {
	for _, pat := range patterns {
		if ok, _ := path.Match(pat, p); ok { //nolint:errcheck // a malformed pattern simply matches nothing
			return true
		}
		if ok, _ := path.Match(pat, path.Base(p)); ok { //nolint:errcheck // same
			return true
		}
	}
	return false
}

func hashFile(root *os.Root, p string) (Entry, error) {
	f, err := root.Open(p)
	if err != nil {
		return Entry{}, fmt.Errorf("open %s: %w", p, err)
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return Entry{}, fmt.Errorf("read %s: %w", p, err)
	}
	return Entry{Path: p, Size: n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

// Plan is what the receiving side must change to equal the source.
type Plan struct {
	Upload []string `json:"upload"` // missing on the host, or there with other bytes
	Delete []string `json:"delete"` // on the host, gone from the source
}

// Diff compares the source manifest with what the host has. Only the content
// hash counts. Both lists are sorted so a run is repeatable.
func Diff(local, remote Manifest) Plan {
	var pl Plan
	for p, e := range local {
		if r, ok := remote[p]; !ok || r.SHA256 != e.SHA256 {
			pl.Upload = append(pl.Upload, p)
		}
	}
	for p := range remote {
		if _, ok := local[p]; !ok {
			pl.Delete = append(pl.Delete, p)
		}
	}
	sort.Strings(pl.Upload)
	sort.Strings(pl.Delete)
	return pl
}
