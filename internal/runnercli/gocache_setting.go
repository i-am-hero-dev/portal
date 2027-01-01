package runnercli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// goSetting is the GOCACHE of `go env -w`: a line in the file that every go command reads
// when it starts. Go writes that file in place, so a go that starts at that moment finds it
// empty and goes on without any setting. The runner changes it often, so it puts a whole
// new file in its place.
type goSetting struct {
	file string
	// written is called before the new file takes its place; for tests.
	written func()
}

var (
	errGoEnvChanged = errors.New("the Go settings changed meanwhile")
	// errGoCacheSet: somebody else set GOCACHE since it was read. Theirs counts.
	errGoCacheSet = errors.New("GOCACHE was set by somebody else meanwhile")
)

const goCacheKey = "GOCACHE="

// get returns the value in the file, "" when there is none.
func (s *goSetting) get() (string, error) {
	text, err := os.ReadFile(s.file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("read the Go settings: %w", err)
	}
	return goCacheIn(string(text)), nil
}

func goCacheIn(settings string) (value string) {
	for line := range strings.Lines(settings) {
		if v, ok := strings.CutPrefix(line, goCacheKey); ok {
			value = strings.TrimRight(v, "\r\n")
		}
	}
	return value
}

// put changes the value from was, "" takes the line away. Everything else in the file
// stays, also what somebody writes to it at the same time. Go refuses to work at all with a
// GOCACHE that is no absolute path, so such a one is never written.
func (s *goSetting) put(was, value string) error {
	if value != "" && !filepath.IsAbs(value) || strings.ContainsAny(value, "\r\n") {
		return fmt.Errorf("%q cannot be a GOCACHE", value)
	}
	for range 3 {
		err := s.tryPut(was, value)
		if !errors.Is(err, errGoEnvChanged) {
			return err
		}
	}
	return errGoEnvChanged
}

func (s *goSetting) tryPut(was, value string) error {
	file := realPath(s.file) // a link to a file in a folder of dotfiles stays a link
	before, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read the Go settings: %w", err)
	}
	if goCacheIn(string(before)) != was {
		return errGoCacheSet
	}
	mode := fs.FileMode(0o644)
	if info, serr := os.Stat(file); serr == nil {
		mode = info.Mode().Perm()
	}
	lines := slices.DeleteFunc(strings.SplitAfter(string(before), "\n"), func(l string) bool {
		return l == "" || strings.HasPrefix(l, goCacheKey)
	})
	if value != "" {
		if n := len(lines); n > 0 && !strings.HasSuffix(lines[n-1], "\n") {
			lines[n-1] += "\n"
		}
		lines = append(lines, goCacheKey+value+"\n")
	}
	if err = os.MkdirAll(filepath.Dir(file), 0o755); err != nil { //nolint:gosec // as Go makes it
		return fmt.Errorf("folder of the Go settings: %w", err)
	}
	tmp := file + ".iamhero"
	if err = os.WriteFile(tmp, []byte(strings.Join(lines, "")), mode); err != nil { //nolint:gosec // the file that go env names
		return fmt.Errorf("write the Go settings: %w", err)
	}
	if s.written != nil {
		s.written()
	}
	if now, rerr := os.ReadFile(file); !bytes.Equal(now, before) || rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
		return errors.Join(errGoEnvChanged, rerr, os.Remove(tmp))
	}
	if err = os.Rename(tmp, file); err != nil {
		return fmt.Errorf("write the Go settings: %w", err)
	}
	return nil
}

// goEnv is what the go commands of this user get that are not given a GOCACHE.
type goEnv struct {
	set   string // GOCACHE in the file, "" = none
	cache string // the folder they use
	tmp   string // GOTMPDIR, "" = not set
	file  string // the file of the settings
}

// readGoEnv reads the value from the file and asks Go only when there is none: with one
// that it refuses, Go says "off" and not which.
func readGoEnv(ctx context.Context) (goEnv, error) {
	v, err := askGoEnv(ctx, "GOTMPDIR", "GOENV")
	if err != nil {
		return goEnv{}, err
	}
	if !filepath.IsAbs(v[1]) {
		return goEnv{}, fmt.Errorf("go env: no file of the settings: %q", v[1])
	}
	e := goEnv{tmp: v[0], file: v[1]}
	if e.set, err = (&goSetting{file: e.file}).get(); err != nil {
		return goEnv{}, err
	}
	if e.cache = e.set; e.cache == "" {
		if v, err = askGoEnv(ctx, "GOCACHE"); err != nil {
			return goEnv{}, err
		}
		e.cache = v[0]
	}
	return e, nil
}

func askGoEnv(ctx context.Context, names ...string) ([]string, error) {
	cmd := exec.CommandContext(ctx, "go", append([]string{"env"}, names...)...) //nolint:gosec // names from here
	cmd.Env = slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, goCacheKey) })
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go env: %w", err)
	}
	v := strings.Split(string(out), "\n")
	if len(v) < len(names) {
		return nil, fmt.Errorf("go env: %q", out)
	}
	return v, nil
}
