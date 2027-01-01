package markdown

import (
	"bytes"
	"errors"
	"strings"

	"github.com/yuin/goldmark"
	gast "github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// ForFile is for a document of a repo shown inside a page: its headings stand
// below an h2 of the page, and every link opens a new tab. resolve gives the
// address of a link written relative to the document ("../plan.md", "#build"),
// and false for one that is whole already. A picture with a relative address
// becomes a link to it: its bytes are in a repo that the reader's browser may
// not open.
//
// Anyone who can commit wrote it, so the size of the result is bounded too: a
// table repeats its columns in every row, and 64 KB of it can become 200 MB.
// ErrTooLong means that the HTML would be longer than limit bytes.
func ForFile(limit int, resolve func(dest string) (string, bool)) Option {
	return func(r *rendering) {
		r.limit = limit
		r.md = newMarkdown(true,
			goldmark.WithParserOptions(parser.WithASTTransformers(util.Prioritized(relativeLinks{resolve}, 500))),
			goldmark.WithRendererOptions(renderer.WithNodeRenderers(util.Prioritized(lowerHeadings("0345666"), 400))),
		)
	}
}

// ErrTooLong refuses a document that becomes too much HTML.
var ErrTooLong = errors.New("the rendered document is too long")

// maxCells bounds the table cells that a document can make.
const maxCells = 200_000

// cells is the most table cells that source can become: the parser fills every
// row up to the columns of the widest one.
func cells(source string) int {
	widest, rows := 0, 0
	for line := range strings.Lines(source) {
		widest, rows = max(widest, strings.Count(line, "|")), rows+1
	}
	return widest * rows
}

// bounded keeps what is written up to a limit and fails after it; 0 = no limit.
type bounded struct {
	bytes.Buffer
	limit int
}

func (b *bounded) Write(p []byte) (int, error) {
	if b.limit > 0 && b.Len()+len(p) > b.limit {
		return 0, ErrTooLong
	}
	return b.Buffer.Write(p)
}

type relativeLinks struct {
	resolve func(dest string) (string, bool)
}

// Transform implements parser.ASTTransformer. The new addresses go through the
// same check as any other when the link is written.
func (r relativeLinks) Transform(doc *gast.Document, _ text.Reader, _ parser.Context) {
	var links []*gast.Link
	var pictures []*gast.Image
	_ = gast.Walk(doc, func(n gast.Node, entering bool) (gast.WalkStatus, error) { //nolint:errcheck // the walker returns no error
		if l, ok := n.(*gast.Link); ok && entering {
			links = append(links, l)
		}
		if p, ok := n.(*gast.Image); ok && entering {
			pictures = append(pictures, p)
		}
		return gast.WalkContinue, nil
	})
	for _, l := range links {
		if to, ok := r.resolve(string(util.UnescapePunctuations(l.Destination))); ok {
			l.Destination = []byte(to)
		}
	}
	for _, p := range pictures {
		to, ok := r.resolve(string(util.UnescapePunctuations(p.Destination)))
		if !ok {
			continue
		}
		link := gast.NewLink()
		link.Destination, link.Title = []byte(to), p.Title
		if !p.HasChildren() {
			link.AppendChild(link, gast.NewString([]byte("picture")))
		}
		for c := p.FirstChild(); c != nil; {
			next := c.NextSibling()
			link.AppendChild(link, c)
			c = next
		}
		if in, inLink := p.Parent().(*gast.Link); inLink { // no link inside a link
			for c := link.FirstChild(); c != nil; {
				next := c.NextSibling()
				in.InsertBefore(in, p, c)
				c = next
			}
			in.RemoveChild(in, p)
			continue
		}
		p.Parent().ReplaceChild(p.Parent(), p, link)
	}
}
