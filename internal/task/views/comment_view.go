package views

import (
	"html"
	"strings"
	"time"

	"github.com/a-h/templ"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/markdown"
	"iamhero.dev/pkg/utc"
)

// commentAuthor names who wrote a comment: the stored name (agents and
// tokens have one), "you" for the signed-in owner, "system" for automatic
// comments. The raw id is only the last resort.
func commentAuthor(c *model.Comment) string {
	switch {
	case c.AuthorName != "":
		return c.AuthorName
	case c.AuthorType == "user" || c.AuthorType == "":
		return "you"
	case c.AuthorType == "system":
		return "system"
	}
	return c.AuthorID
}

// clock is a compact absolute time for timelines.
func clock(t time.Time) string {
	t, now := t.UTC(), utc.Now()
	switch {
	case t.Format("2006-01-02") == now.Format("2006-01-02"):
		return t.Format("15:04")
	case t.Year() == now.Year():
		return t.Format("Jan 02 15:04")
	}
	return t.Format("2006-01-02")
}

// commentTypeClass colours the comment type chip.
func commentTypeClass(t string) string {
	switch t {
	case "progress":
		return "t-c-teal"
	case "blocker":
		return "t-s-red"
	case "review":
		return "t-c-violet"
	}
	return "t-c-gray"
}

// descHTML renders a task description as safe markdown (lists, links,
// code). On a render error it falls back to escaped text — never raw.
func descHTML(md string) string {
	out, err := markdown.RenderToHTML(md)
	if err != nil {
		return html.EscapeString(md)
	}
	return string(out)
}

// reportSummary is the one-line form of a report comment ("" otherwise).
func reportSummary(c *model.Comment) string {
	if c.Report == nil {
		return ""
	}
	return c.Report.Summary
}

// httpsURL returns u as a link target only when it is an https URL; any
// other scheme (javascript:, data:, …) becomes "#". References are
// validated on write too — this is the second check, at render time.
func httpsURL(u string) templ.SafeURL {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(u)), "https://") {
		return templ.SafeURL(u)
	}
	return templ.SafeURL("#")
}
