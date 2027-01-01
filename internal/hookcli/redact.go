// Package hookcli is the Claude Code hook of iamhero (`iamhero hook`).
//
// Claude Code runs the hook once per event with the event JSON on stdin. The
// hook tells iamhero that the session is alive (POST /api/v1/agent-events),
// uploads the session transcript on Stop/SubagentStop, and records the
// current session id for the iamhero channel. It must never fail or slow the
// Claude session: it prints nothing, always exits 0, and all network work
// happens in a detached child process.
package hookcli

import (
	"unicode/utf8"

	"iamhero.dev/pkg/logmask"
)

const redacted = "[REDACTED]"

// Redact replaces every secret-looking part of s with [REDACTED]. The rule is
// the hub's own (pkg/logmask), so what the hook lets out is what the hub would
// have redacted anyway.
func Redact(s string) string {
	return logmask.Secrets(s, redacted)
}

// capString redacts first (so a secret is never cut into something the
// patterns miss), then cuts to n characters (runes, not bytes, so the cut
// never splits UTF-8).
func capString(s string, n int) string {
	s = Redact(s)
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…[truncated]"
}

// cleanValue redacts and caps every string of a decoded JSON value,
// recursively. A string under a secret-named key is replaced whole. Strings
// are cut one by one, never the dumped JSON, so the result stays valid JSON.
func cleanValue(v any, key string, n int) any {
	switch x := v.(type) {
	case string:
		if key != "" && logmask.SecretKey(key) {
			return redacted
		}
		return capString(x, n)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = cleanValue(e, "", n)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = cleanValue(e, k, n)
		}
		return out
	default:
		return v
	}
}
