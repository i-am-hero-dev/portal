package tasktier

import (
	"bytes"

	"gopkg.in/yaml.v3"
)

// fileTier is the file shape of a Tier, in the order a person reads it.
type fileTier struct {
	Name        string     `yaml:"name"`
	Describe    string     `yaml:"describe,omitempty"`
	Paths       []string   `yaml:"paths,omitempty"`
	WholeDiff   bool       `yaml:"whole_diff,omitempty"`
	Unmatched   string     `yaml:"unmatched,omitempty"`
	Split       bool       `yaml:"split,omitempty"`
	Automerge   bool       `yaml:"automerge,omitempty"`
	PersonCheck bool       `yaml:"person_check,omitempty"`
	NoArchitect bool       `yaml:"no_architect,omitempty"`
	Tests       *string    `yaml:"tests,omitempty"`
	TestsCover  []string   `yaml:"tests_cover,omitempty"`
	Reactions   []Reaction `yaml:"reactions,omitempty"`
	Checks      []string   `yaml:"checks,omitempty,flow"`
}

// MarshalYAML writes a set in the tier.yaml format: what the settings forms
// show for editing and what "copy into the repo" would produce. Names are
// always quoted, so "1" stays a string when read back.
func MarshalYAML(s Set) []byte {
	var root yaml.Node
	items := make([]fileTier, len(s))
	for i, t := range s {
		items[i] = fileTier(t)
	}
	_ = root.Encode(map[string]any{keyTiers: items}) // cannot fail for plain structs
	quoteNames(&root)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	_ = enc.Encode(&root) // writing to a bytes.Buffer cannot fail
	_ = enc.Close()
	return buf.Bytes()
}

// quoteNames forces double quotes on every name value.
func quoteNames(n *yaml.Node) {
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == "name" && n.Content[i+1].Kind == yaml.ScalarNode {
				n.Content[i+1].Tag, n.Content[i+1].Style = "!!str", yaml.DoubleQuotedStyle
			}
		}
	}
	for _, c := range n.Content {
		quoteNames(c)
	}
}
