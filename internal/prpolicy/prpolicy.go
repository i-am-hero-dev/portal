// Package prpolicy reads what a repo says about its pull requests: the file
// .iamhero/pull-requests.yaml on its default branch.
//
//	required: true        # a task with code is handed over with a pull request
//	owner_merges:         # iamhero does not merge a change of these by itself
//	  - infra/
//	  - scripts/deploy*
//
// Without the file nothing is required and only the shared list of paths counts. A
// pull request that changes the file is judged by the one on the default branch.
package prpolicy

import (
	"errors"
	"fmt"

	"gopkg.in/yaml.v3"

	"iamhero.dev/pkg/guardpaths"
)

// Path is where a repo keeps the file.
const Path = ".iamhero/pull-requests.yaml"

const (
	maxBytes = 32 << 10
	maxPaths = 200
)

// ErrUnusable: the file is there but cannot be used. Nobody may guess what it
// would have said.
var ErrUnusable = errors.New(Path + " on the default branch cannot be used")

// Policy is what the file says; the zero value is a repo without one.
type Policy struct {
	// Required: a task with code is handed over with a pull request.
	Required bool
	// OwnerMerges are the paths of the repo, besides the shared ones, that iamhero does
	// not merge by itself: a session does, or the owner where they limit agents.
	OwnerMerges []string
	// CI is what CIPath says.
	CI CI
}

// Parse reads the file strictly: an unknown key, a key given twice or a value of
// another kind is an error, never a setting that silently does not count.
func Parse(body []byte) (Policy, error) {
	if len(body) > maxBytes {
		return Policy{}, fmt.Errorf("%w: it is larger than %d KB", ErrUnusable, maxBytes>>10)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(body, &doc); err != nil {
		return Policy{}, fmt.Errorf("%w: %w", ErrUnusable, err)
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return Policy{}, fmt.Errorf("%w: it has no settings", ErrUnusable)
	}
	var p Policy
	seen := map[string]bool{}
	pairs := doc.Content[0].Content
	for i := 0; i+1 < len(pairs); i += 2 {
		key, value := pairs[i], pairs[i+1]
		err := error(nil)
		switch {
		case seen[key.Value]:
			err = errors.New("is given twice")
		case key.Value == "required":
			p.Required, err = boolean(value)
		case key.Value == "owner_merges":
			p.OwnerMerges, err = paths(value)
		default:
			err = errors.New("is not a setting (allowed: required, owner_merges)")
		}
		if err != nil {
			return Policy{}, fmt.Errorf("%w: line %d: %s %w", ErrUnusable, key.Line, key.Value, err)
		}
		seen[key.Value] = true
	}
	return p, nil
}

func boolean(n *yaml.Node) (bool, error) {
	if n.Kind != yaml.ScalarNode || n.Tag != "!!bool" {
		return false, errors.New("must be true or false")
	}
	var v bool
	err := n.Decode(&v)
	return v, err
}

func paths(n *yaml.Node) ([]string, error) {
	if n.Kind != yaml.SequenceNode || len(n.Content) > maxPaths {
		return nil, fmt.Errorf("must be a list of at most %d paths", maxPaths)
	}
	out := make([]string, 0, len(n.Content))
	for _, e := range n.Content {
		if e.Kind != yaml.ScalarNode {
			return nil, errors.New("must be a list of paths")
		}
		if err := guardpaths.CheckPattern(e.Value); err != nil {
			return nil, fmt.Errorf("%q %w", e.Value, err)
		}
		out = append(out, e.Value)
	}
	return out, nil
}
