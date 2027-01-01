package runnercli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// repoView is an empty bare repository in a temporary folder that reads the
// objects of dir. An agent can write the refs, the config, the attributes and
// the replace refs of dir, and with them decide what git shows or runs there.
// None of that reaches the view: it knows commits by their hash only. New
// objects (a merge made again) stay in it.
func repoView(ctx context.Context, dir string) (view string, drop func(), err error) {
	objects, err := gitPath(ctx, dir, "objects")
	if err != nil {
		return "", nil, err
	}
	shallow, err := gitPath(ctx, dir, "shallow")
	if err != nil {
		return "", nil, err
	}
	cut, err := os.ReadFile(shallow) //nolint:gosec // G304: in the git folder of the repo
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", nil, err
	}
	view, err = os.MkdirTemp("", "iamhero-view-")
	if err != nil {
		return "", nil, err
	}
	drop = func() { _ = os.RemoveAll(view) } //nolint:errcheck // a leftover in the temp folder
	for _, d := range []string{"refs", filepath.Join("objects", "info")} {
		err = errors.Join(err, os.MkdirAll(filepath.Join(view, d), 0o700))
	}
	for name, text := range map[string]string{
		"HEAD":   "ref: refs/heads/none\n",
		"config": "[core]\n\trepositoryformatversion = 0\n\tbare = true\n",
		filepath.Join("objects", "info", "alternates"): objects + "\n",
		"shallow": string(cut), // where a clone without the whole history ends
	} {
		if name == "shallow" && text == "" {
			continue
		}
		err = errors.Join(err, os.WriteFile(filepath.Join(view, name), []byte(text), 0o600))
	}
	if err != nil {
		drop()
		return "", nil, fmt.Errorf("make a view of %s: %w", dir, err)
	}
	return view, drop, nil
}

// gitPath is the absolute path of a file in the git folder of dir.
func gitPath(ctx context.Context, dir, name string) (string, error) {
	p, err := Git(ctx, dir, "rev-parse", "--git-path", name)
	if err != nil || filepath.IsAbs(p) {
		return p, err
	}
	return filepath.Abs(filepath.Join(dir, p))
}
