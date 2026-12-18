package views

import (
	"html"

	"iamhero.dev/pkg/markdown"
)

// descHTML renders a project description or overview (written by the owner or by agents,
// so untrusted) as sanitized markdown. It is the only input templ.Raw gets on
// project pages; on a render error the text is shown escaped.
func descHTML(md string) string {
	out, err := markdown.RenderToHTML(md)
	if err != nil {
		return html.EscapeString(md)
	}
	return string(out)
}
