package attachment

import "fmt"

// sizeLabel shows a byte count as KB or MB.
func sizeLabel(n int) string {
	if n >= 1<<20 {
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d KB", (n+1023)/1024)
}

// byKind keeps the attachments of one kind, in order.
func byKind(items []*Attachment, k Kind) []*Attachment {
	out := make([]*Attachment, 0, len(items))
	for _, a := range items {
		if a.Kind() == k {
			out = append(out, a)
		}
	}
	return out
}

// notImages keeps text and documents (listed as rows, not thumbnails).
func notImages(items []*Attachment) []*Attachment {
	out := make([]*Attachment, 0, len(items))
	for _, a := range items {
		if a.Kind() != KindImage {
			out = append(out, a)
		}
	}
	return out
}

// PanelView says whose files a Panel shows and where its requests go, so
// one template serves both tasks and projects.
type PanelView struct {
	Direct  bool
	Title   string // "Attachments" (task) or "Project files" (project)
	BaseURL string // "/tasks/<id>/attachments" or "/projects/<id>/attachments"
	// ProjectFiles and ProjectURL: on a task panel, how many files its
	// project holds and the project page that lists them (0: no line).
	ProjectFiles int
	ProjectURL   string
}
