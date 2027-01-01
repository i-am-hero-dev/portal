// Package mcpserver — tools_source.go maps the structured source of a task
// (where it came from) between the tool JSON and the model. Validation
// (schemes, limits, kinds) is the task service's job; this file only parses
// the two text formats the model stores as numbers and times.
package mcpserver

import "iamhero.dev/internal/task/model"

// SourceIO is a task source as tools take and return it.
type SourceIO struct {
	Kind   string `json:"kind,omitempty" jsonschema:"meeting, chat, email, call, doc or other (default)"`
	Title  string `json:"title,omitempty" jsonschema:"what it was, e.g. Garden club call; max 200 characters"`
	At     string `json:"at,omitempty" jsonschema:"when it happened: YYYY-MM-DD, YYYY-MM-DDTHH:MM or RFC3339 (UTC)"`
	Offset string `json:"offset,omitempty" jsonschema:"position in the recording: 01:13:15, 13:15, 75 (seconds) or 1h13m15s"`
	Quote  string `json:"quote,omitempty" jsonschema:"the sentence the task came from, max 1000 characters"`
	URL    string `json:"url,omitempty" jsonschema:"recording or transcript: https://, http://, vault:<vault>/<path> or obsidian:// (web/http media opens at offset)"`
	Note   string `json:"note,omitempty" jsonschema:"max 500 characters"`
}

// toModelSource converts tool input; nil in, nil out. Format errors are
// validation errors the agent can read and fix.
func toModelSource(in *SourceIO) (*model.Source, error) {
	if in == nil {
		return nil, nil //nolint:nilnil // no source given
	}
	at, err := model.ParseSourceTime(in.At)
	if err != nil {
		return nil, err
	}
	offset, err := model.ParseOffset(in.Offset)
	if err != nil {
		return nil, err
	}
	return &model.Source{Kind: in.Kind, Title: in.Title, At: at, Offset: offset, Quote: in.Quote, URL: in.URL, Note: in.Note}, nil
}

// fromModelSource converts a stored source to tool output; nil when unset.
func fromModelSource(s *model.Source) *SourceIO {
	if s == nil {
		return nil
	}
	out := &SourceIO{Kind: s.Kind, Title: s.Title, Quote: s.Quote, URL: s.URL, Note: s.Note}
	if s.At != nil {
		out.At = model.FormatSourceTime(*s.At)
	}
	if s.Offset > 0 {
		out.Offset = model.FormatOffset(s.Offset)
	}
	return out
}

// sourceHint is appended to the create_task description.
const sourceHint = ` source says where the task came from: "source":{"kind":"meeting","title":"Garden club call","at":"2026-11-14","offset":"01:13:15","quote":"we must order the seeds in March","url":"vault:notes/meetings/2026-11-14.md"} (offset: 01:13:15, 13:15, 75 or 1h13m15s; urls: https, http, vault:, obsidian). ` + vaultLinkHint

// updateSourceHint is appended to the update_task description.
const updateSourceHint = ` source replaces the origin of the task (send the whole object; clear_source:true removes it): {"task_key":"HERO-12","source":{"kind":"meeting","title":"Garden club call","offset":"01:13:15","url":"https://example.com/rec.mp4"}}.`
