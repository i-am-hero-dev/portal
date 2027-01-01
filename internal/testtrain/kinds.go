package testtrain

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/bmatcuk/doublestar/v4"
	"gopkg.in/yaml.v3"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/tasktier"
)

// KindsPath is where a repo names its kinds of tests:
//
//	kinds:
//	  integration:
//	    paths: ["**/*.go"]          # a change of one of these needs the kind
//	    command: make test-integration
//	    limit: 30m
//
// Only the file on the default branch counts: a commit cannot change the command that
// tests it.
const KindsPath = ".iamhero/tests.yaml"

const (
	maxKindsFile = 32 << 10
	maxKinds     = 10
)

// ErrKinds: the file is there and cannot be used. Nobody may guess what it asks for.
var ErrKinds = errors.New(KindsPath + " on the default branch cannot be used")

// Kind is one kind of tests of a repo.
type Kind struct {
	Name    string        `bson:"name"`
	Paths   []string      `bson:"-"`
	Command string        `bson:"command"`
	Limit   time.Duration `bson:"limit"`
	// Run is the job of the commit and kind that a train waits for: Job.Run.
	Run int `bson:"run"`
}

// ParseKinds reads the file strictly, the kinds by name.
func ParseKinds(body []byte) ([]Kind, error) {
	if len(body) > maxKindsFile {
		return nil, fmt.Errorf("%w: it is larger than %d KB", ErrKinds, maxKindsFile>>10)
	}
	var doc struct {
		Kinds map[string]struct {
			Paths   []string `yaml:"paths"`
			Command string   `yaml:"command"`
			Limit   string   `yaml:"limit"`
		} `yaml:"kinds"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(body))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: %w", ErrKinds, err)
	}
	if len(doc.Kinds) == 0 || len(doc.Kinds) > maxKinds {
		return nil, fmt.Errorf("%w: it needs 1 to %d kinds", ErrKinds, maxKinds)
	}
	out := make([]Kind, 0, len(doc.Kinds))
	for name, k := range doc.Kinds {
		limit, err := time.ParseDuration(k.Limit)
		if err != nil {
			return nil, fmt.Errorf("%w: %s: the limit must be a time such as 30m", ErrKinds, name)
		}
		one := Kind{Name: name, Paths: k.Paths, Command: strings.TrimSpace(k.Command), Limit: limit}
		if why := one.wrong(); why != "" {
			return nil, fmt.Errorf("%w: %s: %s", ErrKinds, name, why)
		}
		out = append(out, one)
	}
	slices.SortFunc(out, func(a, b Kind) int { return cmp.Compare(a.Name, b.Name) })
	return out, nil
}

func (k *Kind) wrong() string {
	switch {
	case !kindRe.MatchString(k.Name):
		return "the name must be a short lower case word"
	case k.Command == "" || len(k.Command) > maxCommand || strings.ContainsFunc(k.Command, unicode.IsControl):
		return fmt.Sprintf("the command must be one line of at most %d bytes", maxCommand)
	case k.Limit < time.Second || k.Limit > proto.MaxTestTime || k.Limit%time.Second != 0:
		return "the limit must be in whole seconds, 1s to 2h"
	case len(k.Paths) == 0:
		return "it names no paths"
	}
	for _, p := range k.Paths {
		if why := tasktier.ValidateGlob(p); why != "" {
			return why
		}
	}
	return ""
}

// needed are the kinds that a change of these files needs; all of them when the list is
// not complete.
func needed(kinds []Kind, files []string, complete bool) []Kind {
	if !complete {
		return slices.Clone(kinds)
	}
	var out []Kind
	for i := range kinds {
		if slices.ContainsFunc(files, kinds[i].covers) {
			out = append(out, kinds[i])
		}
	}
	return out
}

func (k *Kind) covers(file string) bool {
	return slices.ContainsFunc(k.Paths, func(p string) bool {
		ok, err := doublestar.Match(p, file)
		return ok && err == nil
	})
}
