package runnercli

import (
	"slices"

	"iamhero.dev/internal/runner/proto"
)

// withTemplateSecrets opens the secrets the run's template gives the agent
// (HERO-286) and adds them to the recipe secrets, so the log masker knows
// their values too. A missing one fails the run before anything starts.
func withTemplateSecrets(r *proto.Run, vals map[string]string) (map[string]string, error) {
	var want []string
	for _, n := range r.AgentSecrets {
		if _, ok := vals[n]; !ok {
			want = append(want, n)
		}
	}
	got, err := openNamed(r, want)
	if err != nil {
		return vals, err
	}
	if len(got) == 0 {
		return vals, nil
	}
	if vals == nil {
		vals = map[string]string{}
	}
	for k, v := range got {
		vals[k] = v
	}
	return vals, nil
}

// templateSecretEnv is NAME=value of the template's secrets, sorted.
func templateSecretEnv(r *proto.Run, vals map[string]string) []string {
	names := slices.Clone(r.AgentSecrets)
	slices.Sort(names)
	out := make([]string, 0, len(names))
	for _, n := range slices.Compact(names) {
		if v, ok := vals[n]; ok {
			out = append(out, n+"="+v)
		}
	}
	return out
}
