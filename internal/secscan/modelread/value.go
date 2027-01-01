package modelread

import (
	"regexp"
	"strings"
)

var (
	// quotedRe is a text or a character on one line: what is in it opens nothing.
	quotedRe = regexp.MustCompile("\"(?:[^\"\\\\]|\\\\.)*\"|'(?:[^'\\\\]|\\\\.)*'|`[^`]*`")
	// openRe is a quote that is left without its other half. An apostrophe in a word is none.
	openRe = regexp.MustCompile("[\"`]|\\B'")
	// escapeRe is a sign that a backslash takes its meaning from.
	escapeRe = regexp.MustCompile(`\\[!-~]`)
	blockRe  = regexp.MustCompile(`(^|\s)[|>][0-9+-]{0,2}$`)
	// rawRe starts a raw text in Rust, goesRe a line that goes on with the one before.
	rawRe  = regexp.MustCompile(`\br(#+)"`)
	goesRe = regexp.MustCompile(`^(\.|\+|\|\||\?\??|&&?)\s`)
	// tagRe is a tag alone in its line, with the value in the next.
	tagRe = regexp.MustCompile(`^<\w[^<>]*>$`)
	// asideRe is a comment inside of a line.
	asideRe = regexp.MustCompile(`/\*.*?\*/`)
	// blockEndRe is a line that ends with the start of a block of code: ") {", ") string {", "=> {".
	// The bracket of a list, as in "[]string{", has no space before it.
	blockEndRe = regexp.MustCompile(`(\)|=>)\s*([\w.*\[\]]+)?\s+\{\s*$`)
	codeEndRe  = regexp.MustCompile(`\s\{\s*$`)
)

// value is a value that may go on in the next lines.
type value struct {
	lang
	on    bool      // it is open
	next  bool      // the next line belongs to it, wherever it stands
	list  bool      // so do the items of a list that stand as deep as the name
	open  int       // so do all until so many brackets are closed
	until string    // so do all up to the quote that closes
	docs  []heredoc // before all else, so do these texts, one after the other
	code  bool      // the block that a line of it opens is code
	flat  bool      // no brackets and no deeper lines belong to it
	said  bool      // it is in a comment: at most the next line belongs to it
}

// opens looks at what follows the name; cut is where the value begins in it. quote is open
// before the name. deeper: the lines that stand deeper belong to the value.
func (v *value) opens(rest string, cut int, quote string, deeper bool) {
	if quote != "" {
		_, after, closed := strings.Cut(rest, quote)
		if !closed {
			v.on, v.until = !v.said, quote
			return
		}
		rest, cut = after, max(0, cut-(len(rest)-len(after)))
	}
	text := strings.TrimSpace(withoutComment(rest[cut:]))
	bare := strings.TrimLeft(text, ":=> \t")
	if !v.said {
		v.until, v.docs = starts(bare), v.heredocs(rest)
	}
	empty := bare == "" && text != ""
	v.next = v.next || empty && !(v.code && strings.HasSuffix(text, ":")) || blockRe.MatchString(bare) || strings.HasSuffix(bare, "=") ||
		strings.HasSuffix(bare, "+") || strings.HasSuffix(bare, `\`)
	v.list = v.list || empty
	if v.until != "" {
		text, _, _ = strings.Cut(quotedRe.ReplaceAllString(text, ""), v.until) // the brackets in the text are none
	}
	_, inside := brackets(rest[:cut] + text)
	inside = inside && !v.flat && !v.said
	if inside {
		v.open = max(v.open, v.count(rest[:cut]+text))
	}
	v.on = v.on || v.next || v.until != "" || len(v.docs) > 0 || v.open > 0 || inside && deeper && !v.code
}

// count is how many brackets a line of the value leaves open, without the block of code at
// its end.
func (v *value) count(text string) int {
	text = withoutComment(text)
	if v.code || blockEndRe.MatchString(text) {
		text = codeEndRe.ReplaceAllString(text, "")
	}
	open, _ := brackets(text)
	return open
}

// holds says whether the line belongs to the open value of a name that stands so deep.
func (v *value) holds(text string, deep int) bool {
	trimmed := strings.TrimSpace(text)
	if len(v.docs) > 0 {
		if after, over := v.docs[0].ends(text, v.lang); over {
			v.docs = v.docs[1:]
			v.open += v.count(after)
		}
		return true
	}
	if v.until != "" {
		if after, closed := v.closes(text); closed {
			v.until, v.docs = "", v.heredocs(after)
			v.open += v.count(after)
		}
		return true
	}
	if v.open > 0 {
		v.docs = v.heredocs(text)
		if v.until = starts(withoutComment(text)); v.until != "" {
			text, _, _ = strings.Cut(quotedRe.ReplaceAllString(text, ""), v.until) // the brackets in the text are none
		}
		v.open += v.count(text)
		return true
	}
	if v.next {
		v.next = false
		if withoutComment(trimmed) != "" {
			v.opens(trimmed, 0, "", true)
			v.next = v.next || tagRe.MatchString(trimmed)
		} else {
			v.next = true
		}
		return true
	}
	if v.code || v.flat || v.said {
		return false
	}
	at := len(text) - len(strings.TrimLeft(text, " \t"))
	return at > deep || goesRe.MatchString(trimmed) || v.list && at == deep && strings.HasPrefix(trimmed, "- ")
}

// starts is the quote that ends the text that the line leaves open, "" when it leaves none.
func starts(line string) string {
	left := quotedRe.ReplaceAllString(line, "") // a quote in here does not close
	raw := rawRe.FindStringSubmatchIndex(line)
	switch {
	case raw != nil && !strings.Contains(line[raw[1]:], `"`+line[raw[2]:raw[3]]):
		return `"` + line[raw[2]:raw[3]]
	case strings.Count(line, `"""`)%2 == 1:
		return `"""`
	case strings.Count(line, "'''")%2 == 1:
		return "'''"
	case strings.Contains(left, "`"), strings.Contains(line, "\\`") && (strings.Count(line, "`")-strings.Count(line, "\\`"))%2 == 1:
		return "`"
	case strings.Contains(left, `"`):
		return `"`
	case strings.HasPrefix(strings.TrimSpace(left), "'"):
		return "'"
	}
	return ""
}

// closes says whether the line ends the text, and what stands behind it.
func (v *value) closes(text string) (after string, closed bool) {
	plain := escapeRe.ReplaceAllString(text, "xx")
	if v.until == "'" || v.until == `"` { // doubled, it stands for itself
		plain = strings.ReplaceAll(plain, v.until+v.until, "xx")
	}
	at := strings.Index(plain, v.until)
	if at < 0 {
		return "", false
	}
	return text[at+len(v.until):], true
}

// openQuote is the quote that text leaves open.
func openQuote(text string) string {
	return strings.TrimSpace(openRe.FindString(quotedRe.ReplaceAllString(text, "")))
}

// withoutComment is the line up to its comment. What looks like one in a text is none.
func withoutComment(text string) string { return upTo(commentRe, text) }

// upTo is the line up to the comment that re finds.
func upTo(re *regexp.Regexp, text string) string {
	plain := quotedRe.ReplaceAllStringFunc(text, func(s string) string { return strings.Repeat("x", len(s)) })
	at := re.FindStringIndex(plain)
	if at == nil {
		return text
	}
	if quote := openRe.FindStringIndex(plain); quote != nil && quote[0] < at[0] {
		return text
	}
	return text[:at[0]]
}

// withoutTexts hides every text of the line, also one that does not end on it.
func withoutTexts(text string) string {
	text = quotedRe.ReplaceAllString(text, mark)
	if at := openRe.FindStringIndex(text); at != nil {
		return text[:at[0]] + mark
	}
	return text
}

// brackets counts those that stay open, without those in a text. inside is false when more are closed than were
// opened: then the name was an argument, and what follows is no value of it.
func brackets(text string) (open int, inside bool) {
	inside = true
	for _, c := range quotedRe.ReplaceAllString(asideRe.ReplaceAllString(text, ""), "") {
		switch c {
		case '(', '[', '{':
			open++
		case ')', ']', '}':
			open--
			inside = inside && open >= 0
		}
	}
	return open, inside
}
