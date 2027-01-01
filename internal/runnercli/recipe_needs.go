package runnercli

import (
	"fmt"
	"sort"

	"gopkg.in/yaml.v3"
)

// needEntry is one item of a recipe's `needs`: a plain name (the hooks get
// the secret) or `{name: X, agent: true}` (the agent gets it too). A secret
// reaches the agent only when the recipe says so (HERO-263): the agent works
// from the task text, which may come from outside, and a secret in its
// environment is one prompt injection away from leaving the machine.
type needEntry struct {
	Name  string
	Agent bool
}

// UnmarshalYAML reads the scalar and the mapping form.
func (n *needEntry) UnmarshalYAML(v *yaml.Node) error {
	if v.Kind == yaml.ScalarNode {
		return v.Decode(&n.Name)
	}
	var m struct {
		Name  string `yaml:"name"`
		Agent bool   `yaml:"agent"`
	}
	if err := v.Decode(&m); err != nil {
		return fmt.Errorf("needs entry: %w", err)
	}
	n.Name, n.Agent = m.Name, m.Agent
	return nil
}

// splitNeeds turns the parsed entries into the names for hooks (all) and the
// names the agent also gets.
func splitNeeds(raw []needEntry) (all, agent []string) {
	for _, e := range raw {
		all = append(all, e.Name)
		if e.Agent {
			agent = append(agent, e.Name)
		}
	}
	return all, agent
}

// agentSecretEnv is NAME=value of the opened secrets that a recipe marked
// `agent: true`, sorted; every other secret stays with the hooks.
func agentSecretEnv(vals map[string]string, rcs []*Recipe) []string {
	set := map[string]bool{}
	for _, rc := range rcs {
		for _, n := range rc.AgentNeeds {
			set[n] = true
		}
	}
	names := make([]string, 0, len(set))
	for n := range set {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []string
	for _, n := range names {
		if v, ok := vals[n]; ok {
			out = append(out, n+"="+v)
		}
	}
	return out
}
