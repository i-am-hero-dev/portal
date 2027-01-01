// Package codelimits holds the checks of the coding rules that a linter does not know
// and no single package owns: the length of a file, tests that need a server
// or a hand-written fake, task keys in comments, and the skill of the agents beside a
// changed MCP tool. The command in check runs them.
package codelimits

import (
	"bufio"
	"bytes"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
)

const (
	// maxLines is the project's limit for a hand-written Go file, tests included.
	maxLines = 255
	// longFile lists the files that were over the limit when tests came under it, each
	// with its length then. It only shrinks: see Changes.
	longFile = "internal/codelimits/long_files.txt"
)

// skipDir: generated or not ours (mocks, dependencies, tool folders, the export tree).
func skipDir(name string) bool {
	switch name {
	case "node_modules", ".git", ".claude", ".playwright-mcp", "mocks", "oss", "log_files":
		return true
	}
	return false
}

func handWritten(rel string) bool {
	return strings.HasSuffix(rel, ".go") && !strings.HasSuffix(rel, "_templ.go")
}

// Lines names the Go files below root that are too long. A listed one may be as long as
// the list says and no longer, and one that got within the limit has to leave the list.
func Lines(root string) ([]string, error) {
	long, err := lists[0].read(root)
	if err != nil {
		return nil, err
	}
	var out []string
	err = walk(root, func(rel string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipDir(d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if !handWritten(rel) {
			return nil
		}
		n, err := countLines(root, rel)
		if err != nil {
			return err
		}
		if n <= maxLines {
			return nil
		}
		if limit := max(long[rel], maxLines); n > limit {
			out = append(out, fmt.Sprintf("%s has %d lines, the limit is %d: split it by responsibility", rel, n, limit))
		}
		delete(long, rel)
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, rel := range slices.Sorted(maps.Keys(long)) {
		out = append(out, fmt.Sprintf("%s is within the limit now, or gone: remove it from %s", rel, longFile))
	}
	return out, nil
}

func countLines(root, rel string) (int, error) {
	raw, err := readFile(root, rel)
	if err != nil {
		return 0, err
	}
	n := 0
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(nil, len(raw)+1)
	for sc.Scan() {
		n++
	}
	return n, sc.Err()
}
