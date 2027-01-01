package modelread

import (
	"regexp"
	"strconv"
	"strings"

	"iamhero.dev/pkg/logmask"
)

const mark = "***"

// line is a line of a diff as the model sees it; no is its number in the new file, 0 for
// one that was removed or that starts a piece.
type line struct {
	no   int
	text string
}

var (
	hunkRe     = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@`)
	keyBeginRe = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY( BLOCK)?-----`)
	keyEndRe   = regexp.MustCompile(`-----END [A-Z0-9 ]*PRIVATE KEY( BLOCK)?-----`)
	// blobRe is a line of nothing but encoded data, as in a private key whose first line
	// is not in the diff; tailRe the last, shorter line of it.
	blobRe = regexp.MustCompile(`^[\s"'+,]*[A-Za-z0-9+/=_-]{40,}(\\n)?[\s"'+,;]*$`)
	tailRe = regexp.MustCompile(`^[\s"'+,]*[A-Za-z0-9+/=_-]+(\\n)?[\s"'+,;]*$`)
	// urlRe is a user and a password in an address, mysqlRe the flag that has no name.
	urlRe   = regexp.MustCompile(`://[^/\s:@]*:[^\s"']*@`)
	mysqlRe = regexp.MustCompile(`(?i)(\bmysql\S*\s.*?-p)[^\s=]+`)
)

// side is what the lines before say about the next one, in the old or in the new file.
type side struct {
	inKey, blob bool
	named
}

// next returns the line without what belongs to a secret, and takes it in. back: the lines
// before it are the rest of a private key.
func (s *side) next(text string) (shown string, back bool) {
	if strings.TrimSpace(text) == "" {
		if s.on && len(s.docs) > 0 {
			s.docs[0].ends(text, s.lang) // only for the line before, which may be joined to this one
		}
		return text, false
	}
	s.tick, s.sub = s.tick || strings.Contains(text, "`"), s.sub || subRe.MatchString(text)
	begins, ends := keyBeginRe.MatchString(text), keyEndRe.MatchString(text)
	if begins || ends || s.inKey {
		back = ends && !begins && !s.inKey
		s.inKey = !ends
		s.keyLine(text)
		return mark, back
	}
	s.blob = blobRe.MatchString(text) || s.blob && tailRe.MatchString(text)
	if shown = s.line(text); s.blob {
		shown = mark
	}
	return shown, false
}

// keyLine takes in a line of a private key. What it opens, joins or ends as a text counts as in
// any other line. But it closes no bracket and ends no function and no value: a key has its lines
// at the edge of the file also deep inside of one.
func (s *side) keyLine(text string) {
	was := s.named
	s.line(text)
	switch {
	case !s.on:
		s.value, s.deep = was.value, was.deep
	case was.on:
		s.open, s.value.next, s.list = max(s.open, was.open), s.value.next || was.next, s.list || was.list
		s.deep = min(s.deep, was.deep)
		// Deeper lines belong to it when they did to the value before.
		if !was.code && !was.flat && !was.said {
			s.code, s.flat, s.said = false, false, false
		}
	}
	if was.fn {
		s.fn, s.fnDeep = true, was.fnDeep
	}
	s.near = max(s.near, was.near)
}

// hidden are the lines of a diff of one file with every secret replaced. It goes line by
// line, so that the numbers stay right. kind: what the name of the file says about it.
func hidden(patch string, kind lang) []line {
	var out []line
	fresh := side{named: named{value: value{lang: kind}}}
	was, now := fresh, fresh
	no, piece := 0, 0
	for text := range strings.SplitSeq(patch, "\n") {
		if m := hunkRe.FindStringSubmatch(text); m != nil {
			no, _ = strconv.Atoi(m[2]) //nolint:errcheck // digits; one too long for an int only gives points that are dropped
			was, now = fresh, fresh
			// Only from the first line on is it known that no backtick stands before.
			was.tick, now.tick = len(m[1]) > 1 || m[1] > "1", len(m[2]) > 1 || m[2] > "1"
			out = append(out, line{text: "@@"}) // git writes a line of the file behind it
			piece = len(out)
			continue
		}
		if text == "" || !strings.Contains("+- ", text[:1]) {
			continue // "\ No newline at end of file"
		}
		sign, rest := text[:1], strings.TrimSuffix(text[1:], "\r")
		was.cr, now.cr = rest != text[1:], rest != text[1:]
		shown, back := rest, false
		if sign != "+" {
			shown, back = was.next(rest)
		}
		if sign != "-" {
			other, b := now.next(rest)
			back = back || b
			switch {
			case shown == rest:
				shown = other
			case other != rest && other != shown: // each file hides another part of it
				shown = mark
			}
		}
		if back {
			for i := piece; i < len(out); i++ {
				out[i].text = out[i].text[:1] + mark
			}
		}
		l := line{text: sign + logmask.Secrets(mysqlRe.ReplaceAllString(urlRe.ReplaceAllString(shown, "://"+mark+"@"), "${1}"+mark), mark)}
		if sign != "-" {
			l.no = no
			no++
		}
		out = append(out, l)
	}
	return out
}
