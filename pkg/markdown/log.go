package markdown

import (
	"github.com/yuin/goldmark"
	gast "github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/util"
)

// mdLog renders one message inside a page that has headings of its own.
var mdLog = newMarkdown(false, plainParser(), goldmark.WithRendererOptions(
	html.WithHardWraps(),
	renderer.WithNodeRenderers(util.Prioritized(logNodes{}, 400)),
))

// ForLog is for a message of an agent in a log: every word is shown, as in
// ForQuestion, a line ends where it ended, and headings stand below those of the
// page. A picture is its label: loading it would tell another site who reads it.
func ForLog(r *rendering) { r.md = mdLog }

// logNodes writes "#" as h4, the page has the levels above it, and no pictures.
type logNodes struct{}

// RegisterFuncs implements renderer.NodeRenderer.
func (logNodes) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(gast.KindImage, func(util.BufWriter, []byte, gast.Node, bool) (gast.WalkStatus, error) {
		return gast.WalkContinue, nil // its children are the label
	})
	lowerHeadings("0456666").RegisterFuncs(reg)
}

// lowerHeadings writes headings below those of the page around them: the digit
// at place n is the level of a heading of level n.
type lowerHeadings string

// RegisterFuncs implements renderer.NodeRenderer.
func (l lowerHeadings) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(gast.KindHeading, func(w util.BufWriter, _ []byte, node gast.Node, entering bool) (gast.WalkStatus, error) {
		n, ok := node.(*gast.Heading)
		if !ok {
			return gast.WalkContinue, nil
		}
		tag := "<h"
		if !entering {
			tag = "</h"
		}
		_, _ = w.WriteString(tag)
		_ = w.WriteByte(l[min(n.Level, 6)])
		_ = w.WriteByte('>')
		return gast.WalkContinue, nil
	})
}
