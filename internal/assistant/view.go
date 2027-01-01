package assistant

import (
	"html"

	"iamhero.dev/pkg/markdown"
)

// PanelData feeds the Assistant panel: the task tab, or the goals chat of a
// project (same streaming code in app.js, different URL and wording).
type PanelData struct {
	// TaskID is the conversation id (task or project); it keys the element ids.
	TaskID   string
	Messages []*Message
	Enabled  bool
	// URL is where the panel is fetched and turns are posted; empty means
	// the task assistant (/tasks/<id>/assistant).
	URL string
	// Title and Hint replace the task wording when set.
	Title, Hint string
	// NoFiles hides attachments (the goals chat has no task to attach to).
	NoFiles bool
	// DirectFiles: the browser sends files past the hub (data-hold-url in app.js).
	DirectFiles bool
}

func (d PanelData) url() string {
	if d.URL != "" {
		return d.URL
	}
	return "/tasks/" + d.TaskID + "/assistant"
}

func (d PanelData) title() string {
	if d.Title != "" {
		return d.Title
	}
	return "Assistant"
}

func (d PanelData) hint() string {
	if d.Hint != "" {
		return d.Hint
	}
	return "· knows this task, acts through iamhero tools"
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
