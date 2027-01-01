package modelread

import (
	"regexp"
	"strings"
)

// lang is what the file says about the text in it.
type lang struct {
	src  bool // the file is code: only there a type or a bracket can stand behind a name
	soft bool // a heredoc may end at a word that stands deeper
	cr   bool // the line ends with a carriage return, for the shell a sign like any other
	tick bool // a backtick stands before, or may stand in the part of the file that is not shown
	sub  bool // so does "$(", "<(" or ">("
}

// heredoc is a text that begins in the next line and goes up to a word in a line of its own.
type heredoc struct {
	op, word string
	quoted   bool // the word has a quote, so no line of the text is joined to the next
	own      bool // the sign can only be one of the language, not of a script in a text
	joined   bool // the line before ended with a backslash: the next is no line of its own
	// tick: the text may stand in a command in backticks. There the shell reads every backslash
	// once before it reads the text. maybe: the line before may be joined for that reason.
	// sub: it may stand in "$(…)", where an old bash joins lines also when the word has a quote.
	tick, sub, maybe bool
	before           []string // what the lines joined to the next one may say so far: each start of the word
	// endless: nobody knows here where the text begins or ends, as when the command, or the word
	// itself, goes on in the next line. All up to the end of the piece belongs to it.
	endless bool
}

// joinsRe is a line that ends with a backslash that no other one takes its meaning from.
var joinsRe = regexp.MustCompile(`(^|[^\\])(\\\\)*\\$`)

var (
	// softExtRe is Ruby, PHP and HCL. All others go by the shell, where only tabs may stand
	// before the word: a text that ends too late hides too much, one that ends too early shows a secret.
	softExtRe = regexp.MustCompile(`^\.(rb|rake|gemspec|php|tf|tfvars|hcl|nomad)$`)
	// opRe is the sign at the start of a text. Behind four or more of "<" is no word but a conflict of git.
	opRe = regexp.MustCompile(`^(<<<|<<[-~]?)([^<]|$)`)
	// mergeRe is the key of YAML that takes in another map.
	mergeRe = regexp.MustCompile(`^[\s-]*<<\s*:(\s|$)`)
	// srcWordRe is the word in code, where "1 << n" is none: with a space only one in capitals.
	srcWordRe = regexp.MustCompile(`^(?:["'\\]?([A-Za-z_][\w-]*)|\s+["'\\]?([A-Z_][A-Z0-9_-]*)\b)`)
	// oddRe is a word in code that begins with a backtick, or with a quote behind a dollar. Ruby
	// and the shells read it each in their own way.
	oddRe = regexp.MustCompile("^\\s*(`|\\$[\"'])")
	// quoteRe is a word that begins with a quote or a backslash, inQuoteRe one with such a sign
	// anywhere up to where the shell ends the word. Neither is the number of a shift.
	quoteRe   = regexp.MustCompile(`^[ \t]*["'\\]`)
	inQuoteRe = regexp.MustCompile(`^[ \t]*(\$\(.*\)|\$\{[^}]*\}|[^ \t"'\\;|&<>()])*["'\\]`)
	// docEndRe is what PHP allows behind the word.
	docEndRe = regexp.MustCompile(`^(\W|$)`)
	hashRe   = regexp.MustCompile(`(^|\s)#`)
)

// heredocs are the texts that the line starts, in their order. One in a text in quotes is none,
// except in a command in it: "$(cat <<EOF". A quote that stays open is not trusted outside of code.
func (l lang) heredocs(line string) []heredoc {
	if !strings.Contains(line, "<<") || mergeRe.MatchString(line) {
		return nil
	}
	if l.src {
		return l.inCode(line)
	}
	return l.read(line, false)
}

// read is heredocs for a line without its comment. noted: it had one.
func (l lang) read(line string, noted bool) []heredoc {
	ret := l.cr
	l.cr = ret && !noted // then it is no part of the word
	var docs []heredoc
	var closers []byte   // what ends the quotes and commands that the place stands in
	at, open := 0, false // how many of them the first text stands in, and whether a quote behind it stays open
	for i := 0; i < len(line); i++ {
		in := byte(0)
		if len(closers) > 0 {
			in = closers[len(closers)-1]
		}
		c, rest := line[i], line[i:]
		switch {
		case c == '\\' && in != '\'':
			i++
		case c == in:
			closers = closers[:len(closers)-1]
		case in != '\'' && strings.HasPrefix(rest, "$("):
			closers = append(closers, ')')
			i++
		case in != '\'' && strings.HasPrefix(rest, "${"):
			closers = append(closers, '}')
			i++
		case in != '\'' && c == '`' && !l.src:
			closers = append(closers, c)
		case in == '\'' || in == '"':
		case in == ')' && c == '(':
			closers = append(closers, ')')
		case (c == '"' || c == '\'' || c == '`') && (l.src && c != '\'' || strings.IndexByte(rest[1:], c) >= 0):
			closers = append(closers, c)
		case c == '"' || c == '\'':
			open = open || len(docs) > 0
		case c == '#' && !l.src && hashRe.MatchString(line[max(0, i-1):i+1]):
			i = len(line)
		case c == '<':
			run := len(rest) - len(strings.TrimLeft(rest, "<"))
			if m := opRe.FindStringSubmatch(rest); m != nil && l.starts(line[:i], m[1], rest[len(m[1]):]) {
				if d, long, ok := l.word(m[1], rest[len(m[1]):]); ok {
					var unsure bool
					d.own, unsure = l.owns(line[:i])
					d.endless = d.endless || unsure && d.op == "<<-"
					// The shell ends such a text at the word without the return, Ruby also with it.
					d.endless = d.endless || ret && l.soft && !d.own && (noted || len(m[1])+long < len(rest))
					// For the shell "~" is a part of the word, for Ruby it is not.
					d.endless = d.endless || d.op == "<<~" && !d.own && (l.src || l.soft)
					if docs = append(docs, d); len(docs) == 1 {
						at = len(closers)
					}
					run, open = len(m[1])+long, open || d.endless
				}
			}
			i += run - 1
		}
	}
	if len(docs) > 0 {
		docs[0].endless = open || len(closers) > at || !l.cr && joinsRe.MatchString(line) ||
			l.tick && (tickWordRe.MatchString(line) || !l.cr && strings.HasSuffix(line, `\`))
		for i := range docs {
			docs[i].tick, docs[i].sub = l.tick, l.sub
		}
	}
	return docs
}

// starts says whether a text can start behind before: not in the middle of a sum. In code a
// shift stands behind a value: a number, a name or a closing bracket. A word in quotes is no
// shift behind these either.
func (l lang) starts(before, op, rest string) bool {
	if l.src {
		return before == "" || strings.ContainsAny(before[len(before)-1:], " \t([{=,:;|&!?\"'`") ||
			op != "<<<" && (inQuoteRe.MatchString(rest) || oddRe.MatchString(rest))
	}
	at := strings.LastIndex(before, "((")
	return at < 0 || strings.Contains(before[at:], "))") || !strings.Contains(rest, "))")
}

// word reads the word behind the sign, and how long it is as it is written.
func (l lang) word(op, rest string) (d heredoc, long int, ok bool) {
	d = heredoc{op: op}
	if op == "<<<" {
		m := srcWordRe.FindStringSubmatch(rest)
		if m == nil || m[1] == "" {
			return d, 0, false
		}
		if rest[0] == '"' || rest[0] == '\'' {
			return d.shell(l, rest)
		}
		return d.name(l, m, rest)
	}
	if !l.src {
		d, long, ok = d.shell(l, rest)
		return d, long, ok || op == "<<~" // alone it is a word for the shell
	}
	if oddRe.MatchString(rest) {
		d.endless = true
		return d, len(rest), true
	}
	m := srcWordRe.FindStringSubmatch(rest)
	switch {
	case quoteRe.MatchString(rest), m == nil && inQuoteRe.MatchString(rest):
		return d.shell(l, rest)
	case m == nil:
		return d, 0, false
	}
	// A quote further on belongs to the word. So does any other sign for the shell, but Ruby and
	// PHP go on with code there.
	next := rest[len(m[0]):]
	d.endless = inQuoteRe.MatchString(rest) || next != "" && !l.soft && strings.IndexByte(" \t;|&<>()`", next[0]) < 0
	return d.name(l, m, rest)
}

// name takes the name that srcWordRe found for the word.
func (d heredoc) name(l lang, m []string, rest string) (_ heredoc, long int, ok bool) {
	if d.word = m[1] + m[2]; len(m[0]) == len(rest) {
		d.word += l.end()
	}
	return d, len(m[0]), true
}

// shell reads the word as the shell does.
func (d heredoc) shell(l lang, rest string) (_ heredoc, long int, ok bool) {
	text := strings.TrimLeft(rest, " \t")
	var word strings.Builder
	if d.op == "<<~" && !l.src && !l.soft {
		word.WriteByte('~') // for the shell it is a part of the word
		text = rest
	}
	quote, i := byte(0), 0
	for ; i < len(text); i++ {
		c := text[i]
		// A command or a variable in the word can have a space or a bracket in it.
		d.endless = d.endless || quote != '\'' && (c == '`' || c == '$' && i+1 < len(text) && (text[i+1] == '(' || text[i+1] == '{'))
		switch {
		case quote != 0 && c == quote:
			quote = 0
		case quote == 0 && c == '$' && i+1 < len(text) && (text[i+1] == '"' || text[i+1] == '\''):
			d.endless = true // some shells drop this sign, for others it is a part of the word
		case quote == 0 && (c == '"' || c == '\''):
			quote, d.quoted = c, true
		case c == '\\' && i+1 < len(text) && (quote == 0 || quote == '"' && strings.IndexByte("$`\"\\", text[i+1]) >= 0):
			i++
			d.quoted = true
			word.WriteByte(text[i])
		case c == '\\' && i+1 == len(text) && quote == 0 && l.cr:
			d.quoted, d.endless = true, d.endless || l.soft // it stands before the carriage return
		case quote == 0 && strings.IndexByte(" \t;|&<>()", c) >= 0:
			d.word = word.String()
			return d, len(rest) - len(text) + i, d.quoted || d.word != ""
		default:
			word.WriteByte(c)
		}
	}
	d.word, d.endless = word.String()+l.end(), d.endless || quote != 0
	return d, len(rest), d.quoted || d.word != ""
}

// end is what the shell still finds at the end of the line.
func (l lang) end() string {
	if l.cr && !l.soft {
		return "\r"
	}
	return ""
}
