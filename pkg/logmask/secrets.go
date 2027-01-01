package logmask

import "regexp"

// secretRe finds the secrets that are not a fixed token shape: key=value
// pairs, Bearer headers and PEM private key blocks (the block spans lines,
// which Masker works line by line and cannot do). The optional quote after the
// key name catches JSON ("token": "abc").
var secretRe = regexp.MustCompile(`(?i)(api[_-]?key|secret|token|password|passwd|bearer)["']?\s*[:=]\s*\S+` +
	`|bearer\s+[A-Za-z0-9._~+/=-]{8,}` +
	`|-----BEGIN[ A-Z]+PRIVATE KEY-----[\s\S]*?-----END[ A-Z]+PRIVATE KEY-----`)

// legacyShapesRe is what the hook client masked before it shared this rule,
// kept as it was: case-insensitive, without word boundaries and with the
// shorter minimums (an sk- key from 16 characters, not 20; AKIA in any case).
// The shared patterns are stricter on purpose (they also run over runner
// logs), so this list stays as a union with them: Secrets must never let out
// something the hook used to redact.
var legacyShapesRe = regexp.MustCompile(`(?i)sk-[A-Za-z0-9_-]{16,}` +
	`|gh[pousr]_[A-Za-z0-9]{20,}` +
	`|github_pat_[A-Za-z0-9_]{20,}` +
	`|AKIA[0-9A-Z]{16}` +
	`|xox[baprs]-[A-Za-z0-9-]{10,}` +
	`|\bih(?:r|rn|rr|k|v)_[A-Za-z0-9_-]{16,}` +
	`|eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`)

// secretKeyRe names a field (a JSON key, a tool parameter) that holds a secret
// whatever its value looks like ({"api_key": "plain"}).
var secretKeyRe = regexp.MustCompile(`(?i)api[_-]?key|secret|token|password|passwd|authorization|bearer`)

// Secrets replaces everything Shapes does plus the hook's older shapes,
// key=value pairs, Bearer headers and PEM key blocks with mark. It is the one redaction rule for text that
// leaves the machine or is stored: the hook client redacts with it before
// sending, and the hub redacts again with it so a client that skips the hook
// cannot store a token.
//
// The three stages run in this order, each over the text the one before left.
// Each only runs when its gate (gate.go) finds a piece of text it cannot match
// without, so ordinary text, which holds none, costs one scan and not fifteen.
func Secrets(s, mark string) string {
	folded := fold(s)
	if hasAny(folded, secretNeedles) {
		s = secretRe.ReplaceAllString(s, mark)
		folded = fold(s)
	}
	if hasAny(folded, legacyNeedles) {
		s = legacyShapesRe.ReplaceAllString(s, mark)
		folded = fold(s)
	}
	return shapesFolded(s, folded, mark)
}

// SecretKey says whether a field name marks its value as a secret.
func SecretKey(name string) bool { return secretKeyRe.MatchString(name) }
