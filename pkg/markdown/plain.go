package markdown

import (
	"strings"

	"github.com/yuin/goldmark"
	gast "github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// mdQuestion renders text that a person decides on. It reads nothing as HTML or
// as a link definition ("[1]: yes"), which markdown would leave out: both are
// ordinary text. Its links open a new tab, so an answer half typed next to them
// stays.
var mdQuestion = newMarkdown(true, plainParser())

// plainParser reads neither HTML nor link definitions. Every instance needs its
// own: extensions add to it.
func plainParser() goldmark.Option {
	return goldmark.WithParser(parser.NewParser(
		parser.WithBlockParsers(
			util.Prioritized(parser.NewSetextHeadingParser(), 100),
			util.Prioritized(parser.NewThematicBreakParser(), 200),
			util.Prioritized(parser.NewListParser(), 300),
			util.Prioritized(parser.NewListItemParser(), 400),
			util.Prioritized(parser.NewCodeBlockParser(), 500),
			util.Prioritized(parser.NewATXHeadingParser(), 600),
			util.Prioritized(parser.NewFencedCodeBlockParser(), 700),
			util.Prioritized(parser.NewBlockquoteParser(), 800),
			util.Prioritized(parser.NewParagraphParser(), 1000),
		),
		parser.WithInlineParsers(
			util.Prioritized(parser.NewCodeSpanParser(), 100),
			util.Prioritized(parser.NewLinkParser(), 200),
			util.Prioritized(parser.NewAutoLinkParser(), 300),
			util.Prioritized(parser.NewEmphasisParser(), 500),
		),
	))
}

// PlainText is the text of markdown on one line, without its signs: a link is
// its label, a list its items. It is not escaped.
func PlainText(source string) string {
	src := []byte(source)
	var b strings.Builder
	_ = gast.Walk(mdQuestion.Parser().Parse(text.NewReader(src)), func(node gast.Node, entering bool) (gast.WalkStatus, error) {
		if !entering {
			if node.Type() == gast.TypeBlock {
				b.WriteString(" ")
			}
			return gast.WalkContinue, nil
		}
		switch n := node.(type) {
		case *gast.Text:
			t := n.Value(src)
			if n.Parent().Kind() != gast.KindCodeSpan {
				t = util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations(t)))
			}
			b.WriteString(string(t))
			if n.SoftLineBreak() || n.HardLineBreak() {
				b.WriteString(" ")
			}
		case *gast.String:
			b.WriteString(string(n.Value))
		case *gast.AutoLink:
			b.WriteString(string(n.Label(src)))
		case *taskKeyNode:
			b.WriteString(string(n.Prefix))
			b.WriteString(string(n.Key))
		case *gast.CodeBlock:
			b.WriteString(string(n.Lines().Value(src)))
		case *gast.FencedCodeBlock:
			b.WriteString(string(n.Lines().Value(src)))
		}
		return gast.WalkContinue, nil
	})
	return strings.Join(strings.Fields(b.String()), " ")
}
