package markdown

import (
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Task keys in text ("see BACKSTAGE-6") become links to /t/<KEY>; the server
// resolves the key to the task (and to "not found" outside the reader's
// tenant or areas), so the renderer needs no database access.
//
// It is an inline parser, not a pass over the rendered HTML, so code spans,
// code blocks and link destinations are never touched.

// kindTaskKey is the AST node kind of a task key reference.
var kindTaskKey = ast.NewNodeKind("TaskKey")

// taskKeyNode is a task key found in text, e.g. "HERO-12".
type taskKeyNode struct {
	ast.BaseInline
	Prefix []byte // the space or punctuation the parser was triggered on
	Key    []byte
}

// Kind implements ast.Node.
func (n *taskKeyNode) Kind() ast.NodeKind { return kindTaskKey }

// Dump implements ast.Node (debug output only).
func (n *taskKeyNode) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, map[string]string{"Key": string(n.Key)}, nil)
}

// taskKeyParser recognises PROJECT-123: 2–10 upper-case letters or digits
// starting with a letter, a dash, and a number without a leading zero —
// the shape project keys and task numbers have (internal/project).
type taskKeyParser struct{}

// keyPrefixes are the characters a key may follow. goldmark offers a
// position to inline parsers only at the start of a line or on a space or
// punctuation, so the parser triggers on these and keeps the character as
// the node's Prefix. Markdown syntax characters ([ * _ ` < ! \ & ~) are not
// in the list, so links and emphasis are parsed as before.
const keyPrefixes = " \t(,;:\"'"

// Trigger: a key starts a line (upper-case letter) or follows a prefix.
func (p *taskKeyParser) Trigger() []byte {
	return []byte("ABCDEFGHIJKLMNOPQRSTUVWXYZ" + keyPrefixes)
}

// Parse matches a key at a word boundary on both sides, so "XHERO-1",
// "HERO-12a" and "id-HERO-3x" are left as text.
func (p *taskKeyParser) Parse(_ ast.Node, block text.Reader, _ parser.Context) ast.Node {
	line, _ := block.PeekLine()
	if len(line) == 0 {
		return nil
	}
	skip := 0
	if !isUpper(line[0]) {
		skip = 1 // the trigger character itself
	} else if isWordByte(block.PrecendingCharacter()) {
		return nil
	}
	n := matchTaskKey(line[skip:])
	if n == 0 {
		return nil
	}
	node := &taskKeyNode{
		Prefix: append([]byte(nil), line[:skip]...),
		Key:    append([]byte(nil), line[skip:skip+n]...),
	}
	block.Advance(skip + n)
	return node
}

// matchTaskKey returns the length of the task key at the start of b, or 0.
func matchTaskKey(b []byte) int {
	i := 0
	for i < len(b) && i < 10 && (isUpper(b[i]) || (i > 0 && isDigit(b[i]))) {
		i++
	}
	if i < 2 || i >= len(b) || b[i] != '-' {
		return 0
	}
	i++
	start := i
	for i < len(b) && i-start < 7 && isDigit(b[i]) {
		i++
	}
	if i == start || b[start] == '0' {
		return 0
	}
	if i < len(b) && (isWordByte(rune(b[i])) || b[i] == '-') {
		return 0
	}
	return i
}

func isUpper(c byte) bool { return c >= 'A' && c <= 'Z' }
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// isWordByte: letters, digits and "_" (ASCII; any non-ASCII rune counts as
// a word character too, so a key glued to Cyrillic text is not linked).
func isWordByte(r rune) bool {
	return r == '_' || r > 127 || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}

// taskKeyRenderer writes the key as an internal link (same tab, no
// target=_blank: it is a page of this app). The key only holds [A-Z0-9-],
// escaping is kept anyway.
type taskKeyRenderer struct{}

// RegisterFuncs implements renderer.NodeRenderer.
func (r *taskKeyRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(kindTaskKey, func(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
		n, ok := node.(*taskKeyNode)
		if !ok || !entering {
			return ast.WalkContinue, nil
		}
		_, _ = w.Write(util.EscapeHTML(n.Prefix))
		k := util.EscapeHTML(n.Key)
		// Inside link text a nested <a> is invalid: print the key as text.
		for p := node.Parent(); p != nil; p = p.Parent() {
			if p.Kind() == ast.KindLink {
				_, _ = w.Write(k)
				return ast.WalkSkipChildren, nil
			}
		}
		_, _ = w.WriteString(`<a href="/t/`)
		_, _ = w.Write(k)
		_, _ = w.WriteString(`" class="t-key-link">`)
		_, _ = w.Write(k)
		_, _ = w.WriteString("</a>")
		return ast.WalkSkipChildren, nil
	})
}
