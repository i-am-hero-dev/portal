// Package logmask removes secrets from text before it is stored or shipped:
// the values the caller knows and the shapes of well-known credentials. The
// runner masks its logs with it (HERO-167); the hub masks what an agent
// writes through its run token (HERO-263).
package logmask

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"
)

// masked replaces a secret in a log line.
const masked = "***"

// minMaskedValue is the shortest secret value that is masked by value: a
// 3-character value would blank out ordinary words. Real credentials are
// longer; the patterns below catch the well-known shapes of the short ones.
const minMaskedValue = 6

// patterns are credential shapes masked wherever they appear, whether or not
// the runner knows the value: a token the agent found in a file or an
// environment it printed is not one of the run's own env vars.
var patterns = []*regexp.Regexp{
	regexp.MustCompile(`\bih(?:r|rn|rr|k|v)_[A-Za-z0-9_-]{16,}`),                       // iamhero API, runner, refresh, webhook and vault tokens
	regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{16,}`),                                  // Anthropic keys
	regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}`),                                      // OpenAI-style keys
	regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{20,}`),                                 // GitHub tokens
	regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}`),                               // GitHub fine-grained tokens
	regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}`),                               // Slack tokens
	regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`),                                // AWS access key ids
	regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{30,}`),                                     // Google API keys
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`), // JWTs
	regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]{12,}`),                       // Authorization headers
}

// userinfoRe is the whole userinfo of a URL, user and password, in
// https://user:password@host: either half can be the secret (a git token as
// the user name with a dummy password), so both go and the scheme and host
// stay. userOnlyRe is a lone user name, which is how a token is often passed
// (https://TOKEN@host, ssh://TOKEN@host); the one user name that is not a
// secret is exactly `git`, the account name of git over ssh.
var (
	userinfoRe = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^\s/:@]+:[^\s/@]*@`)
	userOnlyRe = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)([^\s/:@]+)@`)
)

// gitUser is the only lone user name kept in a URL.
const gitUser = "git"

// maskUserinfo replaces the credentials of every URL in s with mark.
func maskUserinfo(s, mark string) string {
	s = userinfoRe.ReplaceAllString(s, "${1}"+mark+"@")
	return userOnlyRe.ReplaceAllStringFunc(s, func(m string) string {
		parts := userOnlyRe.FindStringSubmatch(m)
		if parts[2] == gitUser {
			return m
		}
		return parts[1] + mark + "@"
	})
}

// assignRe is `name: value` or `name=value` where the name says it is a
// secret; the name is kept and only the value goes.
var assignRe = regexp.MustCompile(`(?i)((?:token|secret|password|passwd|api[_-]?key|private[_-]?key|authorization)["']?\s*[:=]\s*["']?)[^\s"',;}]{6,}`)

var (
	pemBeginRe = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)
	pemEndRe   = regexp.MustCompile(`-----END [A-Z0-9 ]*PRIVATE KEY-----`)
)

// Shapes replaces every well-known credential shape in s (token prefixes,
// JWTs, Bearer headers, the user and password in URL userinfo) with mark. It is the
// stateless part of Masker for callers that keep their own marker and rules
// for key=value pairs and key blocks, such as the agent-event redaction
// (HERO-368): one list of shapes, not a copy per package.
func Shapes(s, mark string) string { return shapesFolded(s, fold(s), mark) }

// shapesFolded is Shapes for a caller that already holds the folded text (see
// gate.go), so Secrets folds a long text once for all its stages.
func shapesFolded(s, folded, mark string) string {
	if hasAny(folded, shapeNeedles) {
		for _, re := range patterns {
			s = re.ReplaceAllString(s, mark)
		}
		folded = fold(s) // the text changed: the user-info gate must look at the new one
	}
	if hasUserinfo(folded) {
		s = maskUserinfo(s, mark)
	}
	return s
}

// Masker removes secrets from a run's output before it leaves the machine
// (HERO-167): the values of the secret env vars the runner passes to the
// run, and the shapes of well-known credentials. It works line by line, so
// a private key spread over many lines is dropped whole. One Masker per run
// and stream; it is not safe for concurrent use.
type Masker struct {
	values *strings.Replacer // nil: no known values
	inKey  bool              // inside a PEM private key block
}

// New returns a Masker for each of values (empty and short ones are ignored), also in
// the form JSON would write them, and the common credential patterns.
func New(values ...string) *Masker {
	seen := map[string]bool{}
	var list []string
	add := func(v string) {
		if len(v) >= minMaskedValue && !seen[v] {
			seen[v] = true
			list = append(list, v)
		}
	}
	for _, v := range values {
		add(v)
		// The agent's tool calls are printed as JSON: a value with a quote or
		// a backslash would not match its plain form there.
		if b, err := json.Marshal(v); err == nil && len(b) > 2 {
			add(string(b[1 : len(b)-1]))
		}
	}
	// The replacer tries old strings in argument order: longest first, so a
	// value that contains another is masked whole.
	sort.Slice(list, func(i, j int) bool { return len(list[i]) > len(list[j]) })
	m := &Masker{}
	if len(list) > 0 {
		pairs := make([]string, 0, 2*len(list))
		for _, v := range list {
			pairs = append(pairs, v, masked)
		}
		m.values = strings.NewReplacer(pairs...)
	}
	return m
}

// Line masks one line (without its newline).
func (m *Masker) Line(s string) string {
	if m.inKey {
		if pemEndRe.MatchString(s) {
			m.inKey = false
		}
		return masked + " (private key)"
	}
	if pemBeginRe.MatchString(s) {
		m.inKey = !pemEndRe.MatchString(s) // a one-line key ends on the same line
		return masked + " (private key)"
	}
	if m.values != nil {
		s = m.values.Replace(s)
	}
	for _, re := range patterns {
		s = re.ReplaceAllString(s, masked)
	}
	s = maskUserinfo(s, masked)
	return assignRe.ReplaceAllString(s, "${1}"+masked)
}

// Text masks every line of s. A key block that ends the text without its END
// line stays masked into the next call, as it would in a stream.
func (m *Masker) Text(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if i == len(lines)-1 && l == "" {
			continue // the empty piece after a final newline is no line
		}
		lines[i] = m.Line(l)
	}
	return strings.Join(lines, "\n")
}

// Fresh is a Masker with the same values and no block state: for a snapshot
// that stands alone, not a continuation of the stream.
func (m *Masker) Fresh() *Masker { return &Masker{values: m.values} }
