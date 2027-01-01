package testfiles

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ShortenJournal removes from the journal of this test run what go test does not look at.
// Go writes down each file that a test opens or asks about, goes through that list after
// the run, and stores it in the build cache beside the result. Tests that walk through big
// folders of their own make millions of lines: a journal of 900 MB, a minute and a half
// of reading it, and a build cache that is full of journals.
//
// What goes is a line that is there already, and a path outside the module that is not
// there any more, such as one in a t.TempDir: Go ignores both, so the result is
// kept and found as before. Call it in TestMain after m.Run, with the working directory that
// the package's tests began in. Without a journal (-count=1) it does nothing.
func ShortenJournal() error {
	f := flag.Lookup("test.testlogfile")
	if f == nil || f.Value.String() == "" {
		return nil
	}
	dir, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("shorten the test journal: %w", err)
	}
	if err := shorten(f.Value.String(), moduleRoot(dir)); err != nil {
		return fmt.Errorf("shorten the test journal: %w", err)
	}
	return nil
}

// moduleRoot is the folder of go.mod, empty when there is none.
func moduleRoot(dir string) string {
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		up := filepath.Dir(dir)
		if up == dir {
			return ""
		}
		dir = up
	}
}

// shorten puts the shorter journal in place in one step: Go reads the old one or the new one.
func shorten(journal, root string) (err error) {
	in, err := os.Open(journal) //nolint:gosec // go test names it
	if err != nil {
		return err
	}
	defer in.Close() //nolint:errcheck // only read
	out, err := os.CreateTemp(filepath.Dir(journal), "journal")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, out.Close(), os.Remove(out.Name()))
		}
	}()
	w := bufio.NewWriter(out)
	if err = copyNeeded(w, bufio.NewReader(in), root); err != nil {
		return err
	}
	if err = w.Flush(); err != nil {
		return err
	}
	if err = os.Rename(out.Name(), journal); err != nil {
		return err
	}
	return out.Close()
}

func copyNeeded(w *bufio.Writer, r *bufio.Reader, root string) error {
	resolved := root
	if p, err := filepath.EvalSymlinks(root); err == nil {
		resolved = p
	}
	seen := map[string]bool{}
	for {
		line, err := r.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if !seen[line] {
			op, name, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
			// A relative path depends on the chdir lines before it, so it stays each time.
			absolute := filepath.IsAbs(name) && op != "chdir"
			seen[line] = absolute || op == "getenv"
			if !absolute || root == "" || within(name, root) || within(name, resolved) || !gone(name) {
				if _, werr := w.WriteString(line); werr != nil {
					return werr
				}
			}
		}
		if err != nil {
			return nil
		}
	}
}

func within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}

func gone(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}
