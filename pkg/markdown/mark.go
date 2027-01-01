// Package markdown — mark.go adds the highlighter syntax ==text== → <mark>
// (HERO-85), the way Obsidian and many editors write it. Built like
// goldmark's own strikethrough (~~text~~): a delimiter run of exactly two
// "=" opens and closes. The text inside is ordinary inline markdown, so it
// is escaped like everything else; the renderer writes only the fixed
// <mark> tags.
package markdown

import (
	gast "github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// KindMark is the AST kind of a highlighted span.
var KindMark = gast.NewNodeKind("Mark")

// markNode is a ==highlighted== span.
type markNode struct{ gast.BaseInline }

func (n *markNode) Kind() gast.NodeKind { return KindMark }

func (n *markNode) Dump(source []byte, level int) { gast.DumpHelper(n, source, level, nil, nil) }

type markDelimiter struct{}

func (markDelimiter) IsDelimiter(b byte) bool { return b == '=' }

func (markDelimiter) CanOpenCloser(opener, closer *parser.Delimiter) bool {
	return opener.Char == closer.Char
}

func (markDelimiter) OnMatch(int) gast.Node { return &markNode{} }

// markParser recognises "==" runs. A run of one "=" or of three or more
// ("a = b", "===") is plain text.
type markParser struct{}

func (markParser) Trigger() []byte { return []byte{'='} }

func (markParser) Parse(_ gast.Node, block text.Reader, pc parser.Context) gast.Node {
	before := block.PrecendingCharacter()
	line, segment := block.PeekLine()
	node := parser.ScanDelimiter(line, before, 2, markDelimiter{})
	if node == nil || node.OriginalLength != 2 || before == '=' {
		return nil
	}
	node.Segment = segment.WithStop(segment.Start + node.OriginalLength)
	block.Advance(node.OriginalLength)
	pc.PushDelimiter(node)
	return node
}

func (markParser) CloseBlock(gast.Node, parser.Context) {}

// markRenderer writes the fixed tags; children render as usual (escaped).
type markRenderer struct{}

func (markRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(KindMark, func(w util.BufWriter, _ []byte, _ gast.Node, entering bool) (gast.WalkStatus, error) {
		if entering {
			_, _ = w.WriteString("<mark>")
		} else {
			_, _ = w.WriteString("</mark>")
		}
		return gast.WalkContinue, nil
	})
}
