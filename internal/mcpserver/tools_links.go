// Package mcpserver — tools_links.go maps the structured links of a task
// between the tool JSON (create_task, update_task, get_task) and the model.
// Validation (schemes, limits) is the task service's job, not repeated here.
package mcpserver

import "iamhero.dev/internal/task/model"

// LinkIO is one task link as tools take and return it.
type LinkIO struct {
	Kind  string `json:"kind,omitempty" jsonschema:"transcript, note, repo, pr, doc, slack, jira or other (default)"`
	Title string `json:"title,omitempty" jsonschema:"short label, max 200 characters"`
	URL   string `json:"url" jsonschema:"https://, http://, vault:<vault>/<path> (a file of your vault, path from its root with extension) or obsidian:// URL, max 2000 characters"`
	Note  string `json:"note,omitempty" jsonschema:"why to open it, max 500 characters"`
}

// toModelLinks converts tool input to model links.
func toModelLinks(in []LinkIO) []model.Link {
	out := make([]model.Link, 0, len(in))
	for _, l := range in {
		out = append(out, model.Link{Kind: l.Kind, Title: l.Title, URL: l.URL, Note: l.Note})
	}
	return out
}

// fromModelLinks converts stored links to tool output; nil when there are none.
func fromModelLinks(in []model.Link) []LinkIO {
	if len(in) == 0 {
		return nil
	}
	out := make([]LinkIO, 0, len(in))
	for _, l := range in {
		out = append(out, LinkIO{Kind: l.Kind, Title: l.Title, URL: l.URL, Note: l.Note})
	}
	return out
}

// createLinksHint is appended to the create_task description: the inline
// example agents copy from.
const createLinksHint = ` links (max 20) say where the task came from and what to read first: "links":[{"kind":"transcript","title":"Standup 26 Nov","url":"vault:notes/meetings/2026-11-26.md","note":"see 12:40"}] (kinds: transcript, note, repo, pr, doc, slack, jira, other; urls: https, http, vault:, obsidian). ` + vaultLinkHint

// updateLinksHint is appended to the update_task description.
const updateLinksHint = ` links replaces the whole list ([] clears, omit to keep): {"task_key":"HERO-12","links":[{"kind":"pr","title":"Fix redirect","url":"https://github.com/acme/app/pull/42"}]}.`
