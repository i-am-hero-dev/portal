// Package promptfence is the one place that fences untrusted text inside an
// LLM prompt. Task titles, descriptions, inbox items and project names are
// written by other people, agents and webhooks; a prompt puts them between
// two markers and tells the model the part between them is data. That only
// holds if the text cannot close the block early, whatever case or spacing it
// writes the closing marker in. Every prompt builder uses a Fence from here
// instead of its own replace, so the rule cannot drift between callers.
package promptfence

import (
	"regexp"
	"strings"
	"unicode"
)

// Fence is one pair of markers (the opening and the closing one) and the
// cleaner for text that goes between them.
type Fence struct {
	name  string
	open  string
	close string
	// re matches the opening or the closing marker in any case, with spaces
	// tolerated inside the marker.
	re *regexp.Regexp
}

// Tags is a fence written as XML-like tags: <name> ... </name>.
func Tags(name string) Fence {
	q := regexp.QuoteMeta(name)
	return Fence{
		name: name, open: "<" + name + ">", close: "</" + name + ">",
		re: regexp.MustCompile(`(?i)<\s*/?\s*` + q + `\s*>`),
	}
}

// Markers is a fence written as <<<NAME ... NAME>>>.
func Markers(name string) Fence {
	q := regexp.QuoteMeta(name)
	return Fence{
		name: name, open: "<<<" + name, close: name + ">>>",
		re: regexp.MustCompile(`(?i)<\s*<\s*<\s*` + q + `|` + q + `\s*>\s*>\s*>`),
	}
}

// Name is the word inside the markers.
func (f Fence) Name() string { return f.name }

// Count is how many opening or closing markers, in any case or spacing, s
// holds. A sealed prompt has exactly two: the builder's own pair.
func (f Fence) Count(s string) int { return len(f.re.FindAllStringIndex(stripInvisible(s), -1)) }

// Open is the opening marker the prompt builder writes itself.
func (f Fence) Open() string { return f.open }

// Close is the closing marker the prompt builder writes itself.
func (f Fence) Close() string { return f.close }

// Clean returns s with every variant of this fence's markers (any case, any
// spacing, Unicode spaces or invisible characters between the letters) replaced by a bracketed
// word, so s can no longer open or close the block. Everything else stays.
func (f Fence) Clean(s string) string {
	s = stripInvisible(s)
	return f.re.ReplaceAllStringFunc(s, func(m string) string {
		if strings.Contains(m, "/") {
			return "[/" + f.name + "]"
		}
		return "[" + f.name + "]"
	})
}

// Wrap puts body between the markers, each on its own line. body must already
// be built from cleaned parts.
func (f Fence) Wrap(body string) string { return f.open + "\n" + body + "\n" + f.close }

// OneLine collapses all whitespace, newlines included, into single spaces, so
// text kept on one line cannot add fake "key: value" lines of its own.
func OneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// stripInvisible normalises text before a marker is looked for: format
// characters (zero-width, soft hyphen, bidi marks, ...: Unicode category Cf)
// are removed, and every other Unicode space (no-break, thin, ideographic, ...:
// category Z) becomes a plain space, and so does every other space-like
// character Go's strings.Fields (OneLine) treats as a separator: VT, FF, CR,
// NEL (U+0085), line and paragraph separators. Go's \s covers ASCII only and
// has no VT or NEL, so without this "TASK\v>>>" would pass the match and then
// OneLine would turn it into a real marker. Only tab and newline stay as they
// are: \s handles them and prompts keep their line structure.
func stripInvisible(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Cf, r):
			return -1
		case r == '\t' || r == '\n':
			return r
		case unicode.Is(unicode.Z, r) || unicode.IsSpace(r):
			return ' '
		}
		return r
	}, s)
}
