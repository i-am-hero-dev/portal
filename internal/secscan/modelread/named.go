package modelread

import (
	"regexp"
	"strings"
)

var (
	// nameRe is a name that says that a secret belongs to it, with a quote that closes it.
	nameRe = regexp.MustCompile(`(?i)[\w.-]*(api[_-]?key|secret|token|passw|passphrase|passcode|pwd|bearer|private[_-]?key|access[_-]?key|authorization|credential|creds\b|\bpass\b|_pass(_|\b)|\b(db|user|root|require|ssh|smtp|mail)pass\b|(?-i:[a-z]Pass\b))[\w.-]*["'` + "`" + `]?`)
	// fieldRe is the field beside such a name, as in "name: DB_PASSWORD" and "value: x".
	fieldRe = regexp.MustCompile(`(?i)[\w.-]*value[\w.-]*["']?(\s*[:=>])`)
	// aloneRe is what stands before a name that has its line for itself.
	aloneRe = regexp.MustCompile(`^[\s"'-]*$`)
	// valueRe is what stands between a name and its value; the value begins behind it.
	valueRe = regexp.MustCompile("^\\s*([:=>\"'`]|[!+<]=\\s)")
	// laterRe is where a value may begin behind code. An apostrophe in a word is no quote.
	laterRe = regexp.MustCompile("[:=>\"`]|\\B'")
	// argRe is what follows an argument or an element. A comma without a space is a list of values.
	argRe = regexp.MustCompile(`^([)\]}]|,\s)`)
	// keyRe is a text that only names a secret, whose value is in the next line: "name: DB_PASSWORD".
	keyRe = regexp.MustCompile(`(?i)(^|[{,])[\s-]*["']?\w*(name|key)["']?\s*[:=]\s*["']?$`)
	// declRe starts a function, whose name counts; condRe a line whose block is code.
	declRe    = regexp.MustCompile(`^\s*((export|default|async|pub|public|private|protected|static)\s+)*(def|func|function|templ|class|fn)\b`)
	condRe    = regexp.MustCompile(`^\s*(}\s*)?(else\s+)?(case|if|elif|for|while|switch|catch)\b`)
	switchRe  = regexp.MustCompile(`^\s*switch\b`)
	commentRe = regexp.MustCompile(`(^|\s)(//|#|--\s).*$`)
	// goesOnRe is a line that ends no function though it is not deeper; headRe the end of the
	// first line of one whose block begins in the next.
	goesOnRe = regexp.MustCompile(`^\s*([){]|//|#|--\s)`)
	headRe   = regexp.MustCompile(`^\([^()]*\)\s*$`)
	// returnRe is what a function gives back; the shell has echo for it.
	returnRe = regexp.MustCompile(`^\s*(return|echo|printf)\b`)
)

const (
	// maxNames is how many names of one line are looked at; behind that all of it is hidden.
	maxNames = 50
	// nearLines is for how many lines from a name on every text in quotes is hidden: the value
	// may be the next argument or field. A switch has its values further down.
	nearLines, nearSwitch = 3, 50
)

// named hides the values that stand behind the name of a secret. It does not know the
// language, so it takes everything for the value until it is over for sure.
type named struct {
	value
	deep   int  // the lines of the value stand deeper than this
	near   int  // for so many lines, this one included, the texts are hidden
	fn     bool // inside a function or a case with such a name: what it returns is a value
	fnDeep int  // its lines stand deeper than this
}

// line returns the line without the values, and takes it in.
func (n *named) line(text string) string {
	if n.on && n.holds(text, n.deep) {
		return mark
	}
	if n.on && !n.src && !n.flat && !n.said && strings.TrimSpace(withoutComment(text)) == "" {
		return mark // a comment ends no block, wherever it stands
	}
	near, deep := max(0, n.near-1), indent(text)
	inFn := n.fn && (deep > n.fnDeep || goesOnRe.MatchString(text))
	*n = named{value: value{lang: n.lang}, deep: deep, near: near, fn: inFn, fnDeep: n.fnDeep}
	shown := n.names(text)
	if at := returnRe.FindStringIndex(text); inFn && at != nil {
		n.opens(text[at[1]:], 0, "", !blockEndRe.MatchString(text))
		n.near = max(n.near, 1)
		if !n.src { // there a text needs no quotes
			shown = text[:at[1]] + " " + mark
		}
	}
	if inFn || nameRe.MatchString(text) { // also before the name, and in a command in quotes
		if docs := n.heredocs(text); len(docs) > 0 {
			n.on, n.docs = true, docs
		}
	}
	if n.near > 0 { // also before the name
		if quote := openQuote(withoutComment(text)); !n.on && quote != "" && quote != "'" {
			n.on, n.until = true, quote
		}
		shown = withoutTexts(shown)
	}
	return shown
}

// names hides what stands behind each name of the line.
func (n *named) names(text string) string {
	cond, decl := condRe.MatchString(text), declRe.MatchString(text)
	if at := fieldRe.FindStringSubmatchIndex(text); at != nil && n.near > 0 && !n.src && !nameRe.MatchString(text) {
		n.follow(text[at[2]:], at[3]-at[2]-1, "")
		return text[:at[3]] + " " + mark
	}
	from := 0
	for range maxNames {
		at := nameRe.FindStringIndex(text[from:])
		if at == nil {
			return text
		}
		start, end := from+at[0], from+at[1]
		before, rest := text[:start], text[end:]
		n.near = max(n.near, nearLines)
		if switchRe.MatchString(text) {
			n.near = nearSwitch
		}
		if cond || decl && strings.HasPrefix(rest, "(") || headRe.MatchString(rest) {
			n.body()
		}
		if keyRe.MatchString(before) {
			n.on, n.next = true, true
		}
		quote := openQuote(before)
		if strings.HasSuffix(text[:end], quote) {
			quote = ""
		}
		comment := withoutComment(before) != before
		src := n.src && quote == "" && !comment && !noCodeRe.MatchString(text) && text[start] != '-'
		n.code, n.said = cond || decl, comment
		// The end of a tag, as in <p class="token">, opens nothing but the next line.
		n.flat = strings.HasPrefix(rest, ">") && strings.HasSuffix(text[:end], `"`)
		if m := strings.TrimRight(valueRe.FindString(rest), " \t"); m != "" {
			n.follow(rest, len(m)-1, quote)
			return text[:end] + m + " " + mark
		}
		opened, _ := brackets(before)
		inside := src && !wordRe.MatchString(rest) && (strings.ContainsAny(rest[:min(1, len(rest))], "([{") || opened > 0 && argRe.MatchString(rest))
		if !inside && !ends(before, rest, src, opened > 0) {
			cut := len(rest) - len(strings.TrimLeft(rest, " \t"))
			// The block of "class Token extends Base {" is no value, that of "password {" is one.
			n.flat = n.flat || src && !assignRe.MatchString(before) && strings.TrimSpace(before) != "" && strings.HasSuffix(strings.TrimSpace(rest), "{")
			n.follow(rest, cut, quote)
			return text[:end] + rest[:cut] + mark
		}
		if short := withoutComment(rest); short != rest {
			rest = short
			text = text[:end] + rest + " " + mark
		}
		// "- --password" and "password" alone have their value in the next line.
		if !n.src && strings.TrimSpace(strings.TrimLeft(rest, `"',`)) == "" && aloneRe.MatchString(before) {
			n.on, n.next = true, true
		}
		later, other := laterRe.FindStringIndex(rest), nameRe.FindStringIndex(rest)
		if later != nil && (other == nil || later[0] < other[0]) {
			n.follow(rest, later[0], quote)
			return text[:end] + rest[:later[1]] + " " + mark
		}
		// The value may be a later argument, or stand in the block of the name.
		if block := strings.TrimSpace(rest) == "{" && strings.TrimSpace(before) == ""; block || inside {
			if open := n.count(rest); open > 0 {
				n.on, n.open = true, max(n.open, open)
			}
			if blockEndRe.MatchString(rest) {
				n.body()
			}
		}
		from = end
	}
	return text[:from] + mark
}

// follow is opens for what stands behind a name, which may end with the block of a function.
func (n *named) follow(rest string, cut int, quote string) {
	if !n.flat && !n.code && blockEndRe.MatchString(strings.TrimSpace(rest)) {
		n.body()
	}
	n.opens(rest, cut, quote, !n.fn || n.code)
}

// body starts a function or a case, except inside of one, which goes on.
func (n *named) body() {
	if !n.fn {
		n.fn, n.fnDeep = true, n.deep
	}
}

// indent is how deep the name of a line stands, behind the sign of a list.
func indent(text string) int { return len(text) - len(strings.TrimLeft(text, " \t-")) }
