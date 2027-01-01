package model

import (
	"bytes"
	"encoding/json"
	"strings"

	"iamhero.dev/pkg/logmask"
)

// Redacted replaces every secret found by Redact.
const Redacted = "[REDACTED]"

// truncatedMark ends a field that was cut at its cap.
const truncatedMark = "…[truncated]"

// Redact replaces obvious secrets in s with Redacted. It is a safety net,
// not a guarantee: file contents and command output can hold other secrets.
func Redact(s string) string {
	return logmask.Secrets(s, Redacted)
}

// CleanField redacts s, then cuts it to max bytes (on a rune boundary) and
// marks the cut. Redaction goes first so a secret is never half-cut into
// something the pattern no longer recognises.
func CleanField(s string, max int) string {
	s = strings.ToValidUTF8(Redact(s), "")
	if len(s) <= max {
		return s
	}
	return Truncate(s, max) + truncatedMark
}

// CleanInput redacts and caps the JSON parameters of a tool call. The JSON
// is parsed and its string values redacted one by one, so the result stays
// valid JSON (running Redact over the text would eat quotes and commas and
// the page could no longer summarise the call). Text that is not JSON, such
// as input the hook cut at its cap, falls back to CleanField.
func CleanInput(s string, max int) string {
	var v any
	if json.Unmarshal([]byte(s), &v) != nil {
		return CleanField(s, max)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // readable <, >, & in commands
	if enc.Encode(redactValue(v, "")) != nil {
		return CleanField(s, max)
	}
	out := strings.TrimSpace(buf.String())
	if len(out) <= max {
		return out
	}
	return Truncate(out, max) + truncatedMark
}

// redactValue walks a decoded JSON value.
func redactValue(v any, key string) any {
	switch x := v.(type) {
	case string:
		if key != "" && logmask.SecretKey(key) {
			return Redacted
		}
		return Redact(x)
	case []any:
		for i := range x {
			x[i] = redactValue(x[i], "")
		}
	case map[string]any:
		for k := range x {
			x[k] = redactValue(x[k], k)
		}
	}
	return v
}
