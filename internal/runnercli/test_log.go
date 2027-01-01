package runnercli

import (
	"bytes"
	"strings"
	"sync"
)

// maxTestLine is the longest line of a test's output that is kept.
const maxTestLine = 64 << 10

// logEnd keeps the end of what is written to it, without credentials. A line is
// masked whole and only then stored, so a cut never parts a secret from the name
// that gives it away; a line that is not finished yet is not shown.
type logEnd struct {
	limit int
	mu    sync.Mutex
	mask  *Masker
	line  []byte // the line being written
	long  bool   // it is longer than maxTestLine: only what may be a part of a key's mark is kept
	buf   []byte // masked lines
}

func newLogEnd(limit int) *logEnd { return &logEnd{limit: limit, mask: NewMasker()} }

func (e *logEnd) Write(p []byte) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for rest := p; len(rest) > 0; {
		part, after, ended := bytes.Cut(rest, []byte("\n"))
		rest = after
		e.line = append(e.line, part...)
		if e.long = e.long || len(e.line) > maxTestLine; e.long {
			e.line = append(e.line[:0], e.mask.Skip(string(e.line))...)
		}
		if ended {
			e.endLine("\n")
		}
	}
	return len(p), nil
}

// finish shows a last line that has no newline. Call it when nothing more is written.
func (e *logEnd) finish() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.line) > 0 || e.long {
		e.endLine("")
	}
}

func (e *logEnd) endLine(newline string) {
	text := "(a line of more than 64 KB is left out)" // its start may end in half a secret
	if !e.long {
		text = e.mask.Line(string(e.line))
	}
	e.line, e.long = e.line[:0], false
	e.buf = append(append(e.buf, text...), newline...)
	if len(e.buf) > 2*e.limit { // cut now and then, not at every line
		e.buf = append([]byte(nil), e.buf[len(e.buf)-e.limit:]...)
	}
}

func (e *logEnd) String() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return strings.ToValidUTF8(string(e.buf[max(0, len(e.buf)-e.limit):]), "?")
}
