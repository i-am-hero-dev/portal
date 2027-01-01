package sessionrelay

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// PiAllowName is the allowlist file in ~/.config/iamhero. One folder per
// line; blank lines and lines starting with # are ignored.
const PiAllowName = "pi-allow"

// PiAllowFile is the allowlist path under home.
func PiAllowFile(home string) string { return filepath.Join(home, ".config", "iamhero", PiAllowName) }

// LoadPiAllow reads the allowed folders. A missing file is an empty list,
// and an empty list allows nothing: installing the extension must not by
// itself open every Pi project to the hub.
func LoadPiAllow(path string) []string {
	f, err := os.Open(path) //nolint:gosec // our own config file
	if err != nil {
		return nil
	}
	defer f.Close() //nolint:errcheck // read only
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || !filepath.IsAbs(line) {
			continue
		}
		out = append(out, filepath.Clean(line))
	}
	return out
}

// PiAllowed says whether cwd is an allowed folder or inside one. The match
// is on whole path elements: /w/app allows /w/app/sub but not /w/app2.
func PiAllowed(allow []string, cwd string) bool {
	if cwd == "" || !filepath.IsAbs(cwd) {
		return false
	}
	cwd = filepath.Clean(cwd)
	for _, a := range allow {
		if cwd == a || a == string(filepath.Separator) || strings.HasPrefix(cwd, a+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// AddPiAllow appends dir to the allowlist unless it is already there.
func AddPiAllow(path, dir string) error {
	dir = filepath.Clean(dir)
	cur := LoadPiAllow(path)
	for _, a := range cur {
		if a == dir {
			return nil
		}
	}
	return writePiAllow(path, append(cur, dir))
}

// RemovePiAllow drops dir from the allowlist.
func RemovePiAllow(path, dir string) error {
	dir = filepath.Clean(dir)
	var keep []string
	for _, a := range LoadPiAllow(path) {
		if a != dir {
			keep = append(keep, a)
		}
	}
	return writePiAllow(path, keep)
}

func writePiAllow(path string, dirs []string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(strings.Join(dirs, "\n")+"\n"), 0o600)
}
