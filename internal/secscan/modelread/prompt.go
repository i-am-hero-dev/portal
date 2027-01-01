// Package modelread turns the changes of a commit into what a model is asked, with the
// secrets hidden, and its answer into points that are checked against it.
package modelread

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/pkg/promptfence"
)

const (
	// maxPart is the longest text of one question, in bytes: some 30 thousand tokens.
	maxPart = 100_000
	// maxParts is how many questions one commit may take.
	maxParts = 6
)

// ErrTooLarge: the commit does not fit into maxParts questions.
var ErrTooLarge = errors.New("too large for a model")

var fence = promptfence.Markers("DIFF")

// Part is one question about a commit.
type Part struct {
	// ID is the same for the same text, so a part that was read is not asked again.
	ID   string
	Text string
	// files are the paths by the name that the model sees, lines the numbers it may name.
	files map[string]string
	lines map[string]map[int]bool
}

// Prompt is the question.
func (p *Part) Prompt() string { return fence.Wrap(p.Text) }

// Parts are the questions about the changed files of a commit, none when nothing in them
// can be read. A file has a number and its extension instead of a name: a name can hold a secret.
func Parts(files []secscan.File) ([]Part, error) {
	b := &builder{}
	for i := range files {
		f := &files[i]
		if f.Patch == "" {
			continue // a binary file, or only another name
		}
		if err := b.file("F"+strconv.Itoa(i+1)+ext(f.Path), f); err != nil {
			return nil, err
		}
	}
	b.end()
	if len(b.parts) > maxParts {
		return nil, ErrTooLarge
	}
	return b.parts, nil
}

var extRe = regexp.MustCompile(`^\.[a-z]{1,8}$`)

func ext(name string) string {
	if e := strings.ToLower(path.Ext(name)); extRe.MatchString(e) {
		return e
	}
	return ""
}

type builder struct {
	parts []Part
	text  strings.Builder
	now   Part
}

func (b *builder) end() {
	if b.text.Len() == 0 {
		return
	}
	b.now.Text = strings.TrimSuffix(b.text.String(), "\n")
	sum := sha256.Sum256([]byte(b.now.Text))
	b.now.ID = hex.EncodeToString(sum[:])
	b.parts, b.now = append(b.parts, b.now), Part{}
	b.text.Reset()
}

// open starts the file in the part that is being made.
func (b *builder) open(name, file string) {
	if b.now.files == nil {
		b.now.files, b.now.lines = map[string]string{}, map[string]map[int]bool{}
	}
	b.now.files[name], b.now.lines[name] = file, map[int]bool{}
	fmt.Fprintf(&b.text, "=== %s\n", name)
}

func (b *builder) file(name string, f *secscan.File) error {
	e := ext(f.Path)
	lines := hidden(f.Patch, lang{src: codeExtRe.MatchString(e), soft: softExtRe.MatchString(e)})
	if len(lines) == 0 {
		return nil
	}
	const room = 64 // for the line that names the file
	if b.text.Len()+room > maxPart {
		b.end()
	}
	b.open(name, f.Path)
	for _, l := range lines {
		text := fence.Clean(l.text)
		if l.no > 0 {
			text = strconv.Itoa(l.no) + " " + text
		}
		if len(text)+room > maxPart {
			return ErrTooLarge
		}
		if b.text.Len()+len(text)+1 > maxPart {
			b.end()
			b.open(name, f.Path)
		}
		b.text.WriteString(text + "\n")
		if l.no > 0 {
			b.now.lines[name][l.no] = true
		}
	}
	return nil
}
