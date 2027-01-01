package runnercli

import (
	"regexp"
	"strings"

	"iamhero.dev/pkg/logmask"
)

// Masker is the shared log masker (pkg/logmask); the hub uses it too.
type Masker = logmask.Masker

// NewMasker masks each of values and the common credential patterns.
func NewMasker(values ...string) *Masker { return logmask.New(values...) }

// secretNameRe picks the env vars of a run whose values are masked.
var secretNameRe = regexp.MustCompile(`(?i)(token|secret|passw|credential|api_?key|private|(^|_)auth(orization)?(_|$))`)

// maskValues are the values of the run's own secrets: the env vars of the
// run whose names say they are secret, plus the credentials the runner
// handed out for it (the MCP token, the model endpoint key). Extra values
// (run secrets, HERO-166) are passed by the caller.
func maskValues(env []string, extra ...string) []string {
	out := append([]string(nil), extra...)
	for _, kv := range env {
		name, val, ok := strings.Cut(kv, "=")
		if ok && secretNameRe.MatchString(name) {
			out = append(out, val)
		}
	}
	return out
}
