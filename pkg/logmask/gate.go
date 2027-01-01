package logmask

import "strings"

// Why a gate: Secrets runs about fifteen regular expressions over every
// prompt, answer and tool call of a session transcript. Go's regexp scans
// byte by byte and the case-insensitive ones are the slowest, so a transcript
// of a few MB took seconds. Every one of those expressions needs a fixed piece
// of text to match at all ("sk-", "ghp_", "token", "://"). Looking for that
// piece with strings.Contains is about a hundred times faster than running
// the expression, so an expression only runs when its piece is in the text.
//
// A gate must never skip an expression that would have matched, so every
// needle below is a text the expression cannot match without, and the text is
// compared in its folded form (see fold). TestSecrets_GateChangesNothing
// checks the result against the ungated rule.

// foldRune maps a rune the way the case-insensitive expressions see it: Go's
// (?i) treats the long s (U+017F) as "s" and the Kelvin sign (U+212A) as "k",
// so "ſecret" and "TOKEN" with a Kelvin sign are matched. Every other ASCII
// letter folds to lower case. Anything else is left alone: no other rune
// folds to an ASCII letter, and the needles hold nothing but ASCII.
func foldRune(r rune) rune {
	switch {
	case r >= 'A' && r <= 'Z':
		return r + 'a' - 'A'
	case r == 'ſ':
		return 's'
	case r == 'K':
		return 'k'
	}
	return r
}

// fold is s as the gates compare it. It is only ever searched, never
// returned, so a changed length does not matter.
func fold(s string) string { return strings.Map(foldRune, s) }

// hasAny reports whether folded contains any of the needles.
func hasAny(folded string, needles []string) bool {
	for _, n := range needles {
		if strings.Contains(folded, n) {
			return true
		}
	}
	return false
}

// secretNeedles: secretRe needs a key word (api key, secret, token, password
// or passwd, bearer) or the start of a private key block.
var secretNeedles = []string{"key", "secret", "token", "passw", "bearer", "-----begin"}

// legacyNeedles: legacyShapesRe needs the start of one of its token shapes
// (sk-, gh?_, github_pat_, AKIA, xox?-, ihr_/ihrn_/ihrr_/ihk_/ihv_, a JWT).
var legacyNeedles = []string{
	"sk-", "ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_",
	"akia", "xox", "ihr", "ihk_", "ihv_", "eyj",
}

// shapeNeedles: the ten expressions in patterns need one of these starts.
var shapeNeedles = []string{
	"sk-", "ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_",
	"akia", "asia", "aiza", "xox", "ihr", "ihk_", "ihv_", "eyj", "bearer",
}

// hasUserinfo: a URL's user and password need "://" and "@".
func hasUserinfo(folded string) bool {
	return strings.Contains(folded, "://") && strings.Contains(folded, "@")
}
