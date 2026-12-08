package assistant

import (
	"html"

	"iamhero.dev/pkg/markdown"
)

// PanelData feeds the Assistant tab.
type PanelData struct {
	TaskID   string
	Messages []*Message
	Enabled  bool
}

// renderMD renders an assistant answer as safe markdown; on a render
// error it falls back to escaped text, never raw.
func renderMD(s string) string {
	out, err := markdown.RenderToHTML(s)
	if err != nil {
		return html.EscapeString(s)
	}
	return string(out)
}
