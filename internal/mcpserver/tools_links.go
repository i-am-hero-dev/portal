// Package mcpserver — tools_links.go maps the structured links of a task
// between the tool JSON (create_task, update_task, get_task) and the model.
// Validation (schemes, limits) is the task service's job, not repeated here.
package mcpserver

import "iamhero.dev/internal/task/model"

// LinkIO is one task link as tools take and return it.
type LinkIO struct {
	Kind  string `json:"kind,omitempty" jsonschema:"transcript, note, repo, pr, doc, slack, jira, file (a file of a connected GitHub repo at a commit), checks (this task checks another one) or other (default)"`
	Title string `json:"title,omitempty" jsonschema:"short label, max 200 characters"`
	URL   string `json:"url,omitempty" jsonschema:"required, except for kind file with repo, sha and path. https://, http://, vault:<vault>/<path> (a file of your vault, path from its root with extension) or obsidian:// URL, max 2000 characters; with kind checks the key of the checked task such as HERO-12"`
	Note  string `json:"note,omitempty" jsonschema:"why to open it, max 500 characters"`
	// Scenarios say what a check task stands for: the checked task closes without them.
	Scenarios []string `json:"scenarios,omitempty" jsonschema:"kind checks: the ids of the @manual scenarios of the checked task that this one answers, such as S2. Only these no longer keep the checked task open"`
	Repo      string   `json:"repo,omitempty" jsonschema:"kind file: owner/name; may be given with sha and path instead of url"`
	SHA       string   `json:"sha,omitempty" jsonschema:"kind file: the commit SHA, never a branch"`
	Path      string   `json:"path,omitempty" jsonschema:"kind file: path from the root of the repo"`
	// The rest is output of get_task. It is accepted as input, and ignored, so
	// that an agent can send a list back as it got it.
	State       string `json:"state,omitempty" jsonschema:"output only, kind file: reading, ready or failed"`
	Problem     string `json:"problem,omitempty" jsonschema:"output only, kind file: why the file could not be read"`
	DownloadURL string `json:"download_url,omitempty" jsonschema:"output only, kind file: plain HTTP link to the bytes, valid 10 minutes"`
}

// toModel is the link to store. A file may be named by its parts.
func (l *LinkIO) toModel() model.Link {
	u := l.URL
	if u == "" && l.Repo != "" && l.SHA != "" && l.Path != "" {
		u = model.RepoFile{Repo: l.Repo, SHA: l.SHA, Path: l.Path}.URL()
	}
	return model.Link{Kind: l.Kind, Title: l.Title, URL: u, Note: l.Note, Scenarios: l.Scenarios}
}

// toModelLinks converts tool input to model links.
func toModelLinks(in []LinkIO) []model.Link {
	out := make([]model.Link, 0, len(in))
	for i := range in {
		out = append(out, in[i].toModel())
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
		out = append(out, LinkIO{Kind: l.Kind, Title: l.Title, URL: l.URL, Note: l.Note, Scenarios: l.Scenarios})
	}
	return out
}

// createLinksHint is appended to the create_task description: the inline
// example agents copy from.
const createLinksHint = ` links (max 20) say where the task came from and what to read first: "links":[{"kind":"transcript","title":"Standup 14 Nov","url":"vault:notes/meetings/2026-11-14.md","note":"see 12:40"}] (kinds: transcript, note, repo, pr, doc, slack, jira, file, checks, other; urls: https, http, vault:, obsidian; for checks the key of the task this one checks). ` + vaultLinkHint

// updateLinksHint is appended to the update_task description.
const updateLinksHint = ` links replaces the whole list ([] clears, omit to keep): {"task_key":"HERO-12","links":[{"kind":"pr","title":"Fix redirect","url":"https://github.com/acme/app/pull/42"}]}.`
