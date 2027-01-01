package runnercli

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ignoredInTheWay names a file that git ignores in dir and that a merge of tip
// would overwrite without a word, because tip has a file or a folder there; ""
// when there is none. An .env of the owner is such a file.
func ignoredInTheWay(ctx context.Context, dir, head, tip string) (string, error) {
	ignored, err := gitRun(ctx, dir, nil, []string{"ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z"})
	if err != nil || len(ignored) == 0 {
		return "", err
	}
	added, err := gitRun(ctx, dir, nil, []string{"diff", "--name-only", "--no-renames", "--diff-filter=A", "-z", head, tip})
	if err != nil {
		return "", err
	}
	same := func(s string) string { return s }
	if fold, _ := Git(ctx, dir, "config", "--type=bool", "--get", "core.ignorecase"); fold == "true" { //nolint:errcheck // not set
		same = strings.ToLower // .ENV and .env are one file on this disk
	}
	for name := range strings.SplitSeq(strings.TrimSuffix(string(ignored), "\x00"), "\x00") {
		file, folder := same(name), strings.HasSuffix(name, "/")
		for path := range strings.SplitSeq(string(added), "\x00") {
			p := same(path)
			switch {
			case p == "":
			case p+"/" == file, p == file, strings.HasPrefix(file, p+"/"), !folder && strings.HasPrefix(p, file+"/"):
				return name, nil
			case folder && strings.HasPrefix(p, file):
				// Git names only the ignored folder, not what is in it.
				if there, lerr := inTheWay(dir, path); lerr != nil || there != "" {
					return there, lerr
				}
			}
		}
	}
	return "", nil
}

// inTheWay names what is in dir where git would put the file path: something at
// that very place, or above it a file or a link that would have to become a
// folder. "" when the place is free.
func inTheWay(dir, path string) (string, error) {
	for i := 0; i <= len(path); i++ {
		if i < len(path) && path[i] != '/' {
			continue
		}
		at, err := os.Lstat(filepath.Join(dir, path[:i]))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return "", nil
		case err != nil:
			return "", err
		case i == len(path) || !at.IsDir():
			return path[:i], nil
		}
	}
	return "", nil
}
