package model

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// DeployPathsFile is where a repo says what its deploy does not ship, by the part
// of the product it belongs to:
//
//	not_in_deploy:
//	  runner:
//	    - internal/demo/  # a folder with all below it
//	    - scripts/demo.sh # one file
const DeployPathsFile = ".iamhero/release.yaml"

// DeployPath is a file, or a folder that ends in /, that the deploy does not ship.
type DeployPath struct{ Part, Path string }

// partName is short: the Release card shows it.
var partName = regexp.MustCompile(`^[a-z][a-z0-9 -]{0,18}[a-z0-9]$`)

const (
	maxDeployPathsBytes = 32 << 10
	maxDeployPaths      = 200
)

// ParseDeployPaths reads DeployPathsFile strictly: with any mistake in it nothing
// is left out of the deploy.
func ParseDeployPaths(body []byte) ([]DeployPath, error) {
	if len(body) > maxDeployPathsBytes {
		return nil, fmt.Errorf("%s is larger than %d KB", DeployPathsFile, maxDeployPathsBytes>>10)
	}
	var file struct {
		NotInDeploy map[string][]string `yaml:"not_in_deploy"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(body))
	dec.KnownFields(true)
	if err := dec.Decode(&file); err != nil {
		return nil, fmt.Errorf("%s: %w", DeployPathsFile, err)
	}
	var out []DeployPath
	for _, part := range slices.Sorted(maps.Keys(file.NotInDeploy)) {
		if !partName.MatchString(part) {
			return nil, fmt.Errorf("%s: %q is not a name of 2 to 20 small letters and digits", DeployPathsFile, part)
		}
		for _, p := range file.NotInDeploy[part] {
			if err := checkDeployPath(p); err != nil {
				return nil, fmt.Errorf("%s: %q %w", DeployPathsFile, p, err)
			}
			out = append(out, DeployPath{Part: part, Path: p})
		}
	}
	if len(out) > maxDeployPaths {
		return nil, fmt.Errorf("%s has more than %d paths", DeployPathsFile, maxDeployPaths)
	}
	return out, nil
}

func checkDeployPath(p string) error {
	name := strings.TrimSuffix(p, "/")
	switch {
	case name == "" || name == "." || name == ".." || strings.HasPrefix(name, "../") || strings.HasPrefix(name, "/") || path.Clean(name) != name:
		return errors.New("is not a path from the top folder of the repo")
	case strings.ContainsAny(name, "*?[\\") || strings.TrimSpace(name) != name:
		return errors.New("has a pattern or a space at its end: only whole names count")
	}
	return nil
}

// NotInDeploy names the parts that files belong to, both names of a rename among
// them, when they change nothing that the deploy ships: each is a text or on the
// list, and one with code at least is on it. "" means that the deploy may ship them,
// or that all are texts, see TextOnly.
func NotInDeploy(files []string, list []DeployPath) string {
	var parts []string
	for _, f := range files {
		if isText(f) {
			continue
		}
		i := slices.IndexFunc(list, func(p DeployPath) bool {
			return f == p.Path || strings.HasSuffix(p.Path, "/") && strings.HasPrefix(f, p.Path)
		})
		if i < 0 {
			return ""
		}
		parts = append(parts, list[i].Part)
	}
	slices.Sort(parts)
	return strings.Join(slices.Compact(parts), ", ")
}

// DeployPathsID names a list, "" for an empty one: a commit judged by another list
// is judged again.
func DeployPathsID(list []DeployPath) string {
	if len(list) == 0 {
		return ""
	}
	var lines []string
	for _, p := range list {
		lines = append(lines, p.Part+":"+p.Path)
	}
	slices.Sort(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:8])
}
