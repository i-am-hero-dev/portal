package rules

import (
	"path"
	"regexp"
	"strings"

	"iamhero.dev/pkg/logmask"
	"iamhero.dev/pkg/safehttp"
)

// The names of the rules, as they are stored.
const (
	Secret  = "secret"
	Exec    = "exec"
	Webhook = "webhook"
	Script  = "inline-script"
	Raw     = "templ-raw"
)

// Says is what a rule found, in words for the page. An unknown rule is its name.
func Says(rule string) string {
	switch rule {
	case Secret:
		return "looks like a secret"
	case Exec:
		return "starts a program with an argument that is not fixed"
	case Webhook:
		return "a webhook address that is not https or not public"
	case Script:
		return "script code inside a page"
	case Raw:
		return "HTML that is not escaped"
	}
	return rule
}

// holding are the rules whose finding holds its commit; a rule that is not here does not.
var holding = map[string]bool{Secret: true}

// Holds says whether a finding of the rule, made by the model when not empty, holds its
// commit. A model alone does not stop a release.
func Holds(rule, model string) bool { return model == "" && holding[rule] }

// Hit is a line that a rule found.
type Hit struct {
	Rule string
	Line int
}

// Check runs every rule that fits the file over some of its lines.
func Check(file string, lines []Line) []Hit {
	var out []Hit
	for _, l := range lines {
		for _, r := range all {
			if r.fits(file) && r.found(l.Text) {
				out = append(out, Hit{Rule: r.name, Line: l.No})
			}
		}
	}
	return out
}

// Fits says whether the rule looks at a file of this name.
func Fits(rule, file string) bool {
	for _, r := range all {
		if r.name == rule {
			return r.fits(file)
		}
	}
	return false
}

// Widens says whether a rule that did not look at a file does so under its new name.
func Widens(was, now string) bool {
	for _, r := range all {
		if r.fits(now) && !r.fits(was) {
			return true
		}
	}
	return false
}

var all = []struct {
	name  string
	fits  func(file string) bool
	found func(line string) bool
}{
	{Secret, func(string) bool { return true }, hasSecret},
	{Exec, isGo, startsProgram},
	{Webhook, func(f string) bool { return !isTest(f) && !isGenerated(f) }, badWebhook},
	{Script, isTempl, hasScript},
	{Raw, func(f string) bool { return isTempl(f) || isGo(f) }, func(l string) bool { return strings.Contains(l, "templ.Raw(") }},
}

func isTest(f string) bool { return strings.HasSuffix(f, "_test.go") }

func isGenerated(f string) bool { return strings.HasSuffix(f, "_templ.go") }

// isGo: Go code that a person wrote and that runs in the product.
func isGo(f string) bool {
	return path.Ext(f) == ".go" && !isTest(f) && !isGenerated(f)
}

func isTempl(f string) bool { return path.Ext(f) == ".templ" }

var privateKeyRe = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY( BLOCK)?-----`)

func hasSecret(l string) bool { return logmask.Shapes(l, "") != l || privateKeyRe.MatchString(l) }

var (
	execRe = regexp.MustCompile(`\bexec\.Command(Context)?\(`)
	// fixedArgs is string literals up to the closing bracket.
	fixedArgs = regexp.MustCompile("^\\s*(?:\"(?:[^\"\\\\]|\\\\.)*\"|`[^`]*`)(?:\\s*,\\s*(?:\"(?:[^\"\\\\]|\\\\.)*\"|`[^`]*`))*\\s*,?\\s*\\)")
	// ctxArg is the context in front of them: a name, or a call without arguments.
	ctxArg = regexp.MustCompile(`^\s*[\w.]+(?:\(\))?\s*,`)
)

// startsProgram: one call on the line has an argument that is no string literal.
// A call that goes on in the next line counts too: the line alone does not tell.
func startsProgram(l string) bool {
	for _, at := range execRe.FindAllStringSubmatchIndex(l, -1) {
		args := l[at[1]:]
		if at[2] >= 0 { // CommandContext
			ctx := ctxArg.FindString(args)
			if ctx == "" {
				return true
			}
			args = args[len(ctx):]
		}
		if !fixedArgs.MatchString(args) {
			return true
		}
	}
	return false
}

var urlRe = regexp.MustCompile("(?i)\\b[a-z][a-z0-9+.-]*://[^\\s\"'`<>()]+")

var (
	// origin is the scheme, host and port: the rest does not matter to the rule and may
	// have a part that is filled in later, which is no valid address.
	origin = regexp.MustCompile(`^[^:]+://[^/?#]*`)
	// openHost: the host is filled in later, so the line does not tell what it is.
	openHost = regexp.MustCompile(`(?i)^https://[^:]*[%${]`)
	openPort = regexp.MustCompile(`:[%${].*$`)
)

func badWebhook(l string) bool {
	if !strings.Contains(strings.ToLower(l), "webhook") {
		return false
	}
	for _, u := range urlRe.FindAllString(l, -1) {
		if u = origin.FindString(u); openHost.MatchString(u) {
			continue
		}
		u = openPort.ReplaceAllString(u, ":443") + "/"
		if safehttp.ValidateWebhookURL(u) != nil {
			return true
		}
	}
	return false
}

var (
	// scriptTag also takes a tag that goes on in the next line: the line alone does not tell.
	scriptTag = regexp.MustCompile(`(?i)<script\b[^>]*(>|$)`)
	// scriptBlock is the script function of templ.
	scriptBlock = regexp.MustCompile(`^\s*script\s+\w+\(`)
	srcAttr     = regexp.MustCompile(`(?i)\ssrc\s*=`)
	scriptRe    = regexp.MustCompile(`(?i)[\s"']on[a-z]+(=|\s*=\s*["'{])|"on[a-z]+":|hx-on|javascript:`)
)

func hasScript(l string) bool {
	for _, tag := range scriptTag.FindAllString(l, -1) {
		if !srcAttr.MatchString(tag) {
			return true
		}
	}
	return scriptBlock.MatchString(l) || scriptRe.MatchString(l)
}
