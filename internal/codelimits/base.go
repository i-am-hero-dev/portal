package codelimits

import (
	"archive/tar"
	"errors"
	"go/token"
	"io"
	"slices"
	"strings"
)

// atBase parses the files of where the branch left, as sources does those of the tree.
func (d *diff) atBase() ([]*source, error) {
	archive, err := git(d.root, "archive", "--format=tar", d.from)
	if err != nil {
		return nil, err
	}
	var out []*source
	fset := token.NewFileSet()
	for r := tar.NewReader(strings.NewReader(archive)); ; {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		dirs := strings.Split(h.Name, "/")
		dirs = dirs[:len(dirs)-1]
		if !handWritten(h.Name) || slices.ContainsFunc(dirs, skipDir) || slices.Contains(dirs, "testdata") {
			continue
		}
		text, err := io.ReadAll(r)
		if err != nil {
			return nil, err
		}
		f, err := parse(fset, h.Name, text)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
}
