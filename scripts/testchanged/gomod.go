package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// goMod is what `go mod edit -json` says: the required modules, and all else as it is.
type goMod struct {
	versions map[string]string
	rest     map[string]json.RawMessage
}

func readGoMod(dir, file string) (goMod, error) {
	m := goMod{versions: map[string]string{}}
	out, err := run(dir, "go", "mod", "edit", "-json", file)
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal([]byte(out), &m.rest); err != nil {
		return m, fmt.Errorf("read go.mod: %w", err)
	}
	var required []struct{ Path, Version string }
	if raw, ok := m.rest["Require"]; ok {
		if err := json.Unmarshal(raw, &required); err != nil {
			return m, fmt.Errorf("read go.mod: %w", err)
		}
	}
	for _, r := range required {
		m.versions[r.Path] = r.Version
	}
	delete(m.rest, "Require")
	return m, nil
}

// changedModules are the modules that go.mod requires in another version than at the
// commit from, new and removed ones included. all says that more than that changed, such as the go
// directive: then every package may behave in another way.
func changedModules(dir, from string) (modules []string, all bool, err error) {
	old, err := run(dir, "git", "show", from+":go.mod")
	if err != nil {
		return nil, true, nil //nolint:nilerr // there was none: all is new
	}
	tmp, err := os.MkdirTemp("", "testchanged-")
	if err != nil {
		return nil, false, err
	}
	defer os.RemoveAll(tmp) //nolint:errcheck // a folder for temporary files
	file := filepath.Join(tmp, "go.mod")
	if err = os.WriteFile(file, []byte(old), 0o600); err != nil {
		return nil, false, err
	}
	before, err := readGoMod(dir, file)
	if err != nil {
		return nil, false, err
	}
	now, err := readGoMod(dir, "go.mod")
	if err != nil {
		return nil, false, err
	}
	if !maps.EqualFunc(before.rest, now.rest, func(a, b json.RawMessage) bool { return string(a) == string(b) }) {
		return nil, true, nil
	}
	for path, v := range now.versions {
		if before.versions[path] != v {
			modules = append(modules, path)
		}
	}
	for path := range before.versions {
		if _, stays := now.versions[path]; !stays {
			modules = append(modules, path)
		}
	}
	slices.Sort(modules)
	return modules, false, nil
}

// usersOfChangedModules is usersOf for what go.mod says now, when it is one of the files.
func usersOfChangedModules(dir, base string, files []string) (users map[string]bool, all bool, err error) {
	if !slices.Contains(files, "go.mod") {
		return nil, false, nil
	}
	from, err := leftAt(dir, base)
	if err != nil {
		return nil, false, err
	}
	modules, all, err := changedModules(dir, from)
	if err != nil || all {
		return nil, all, err
	}
	users, err = usersOf(dir, modules)
	return users, false, err
}

// usersOf are the packages whose code or tests use one of the modules, at any depth. It
// asks for the test binaries too: `go list` names the imports of a test one level deep.
func usersOf(dir string, modules []string) (map[string]bool, error) {
	users := map[string]bool{}
	if len(modules) == 0 {
		return users, nil
	}
	out, err := run(dir, "go", "list", "-e", "-deps", "-test", "-tags=integration", "-json=ImportPath,ForTest,Module,DepOnly,Deps", everything)
	if err != nil {
		return nil, err
	}
	type pkg struct {
		ImportPath string
		ForTest    string
		Module     *struct{ Path string }
		DepOnly    bool
		Deps       []string
	}
	of := map[string]bool{} // the packages of the modules; dependencies are listed first
	for dec := json.NewDecoder(strings.NewReader(out)); ; {
		var p pkg
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			return users, nil
		} else if err != nil {
			return nil, fmt.Errorf("read go list: %w", err)
		}
		from := ""
		if p.Module != nil {
			from = p.Module.Path
		}
		if slices.ContainsFunc(modules, func(m string) bool { return comesFrom(m, p.ImportPath, from) }) {
			of[p.ImportPath] = true
		}
		if !p.DepOnly && slices.ContainsFunc(p.Deps, func(d string) bool { return of[d] }) {
			// "x", "x [x.test]" and "x.test" are all of the package x.
			path, _, _ := strings.Cut(p.ImportPath, " ")
			if p.ForTest != "" {
				path = p.ForTest
			}
			users[strings.TrimSuffix(path, ".test")] = true
		}
	}
}

// comesFrom says whether a package of the module from is one of the changed module m. By
// its path alone it is one when go could not find it, because go.sum does not know the
// new version yet (from is ""), and when m is gone and a module above it has the package.
func comesFrom(m, pkg, from string) bool {
	return from == m || len(from) < len(m) && strings.HasPrefix(pkg+"/", m+"/")
}
