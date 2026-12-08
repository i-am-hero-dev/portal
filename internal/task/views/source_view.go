package views

import (
	"strings"

	"github.com/a-h/templ"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/vaultlink"
)

// SourceData feeds the source row of the task page and its edit form. Every
// text field is untrusted (agents write them): templ escapes them, and the
// URL becomes an href only through sourceHref.
type SourceData struct {
	TaskID string
	// Set is false for a task without a source: the row shrinks to the
	// "+ SOURCE" chip.
	Set    bool
	Kind   string
	Title  string
	At     string // "2026-11-26" or "2026-11-26 14:05"; also the form value
	Offset string // "01:13:15"; also the form value
	// OffsetSec is the position in seconds, used to build the play link.
	OffsetSec int
	Quote     string
	URL       string
	Note      string
}

// NewSourceData converts a task's stored source for display; nil gives the
// empty state.
func NewSourceData(taskID string, s *model.Source) SourceData {
	d := SourceData{TaskID: taskID}
	if s == nil {
		return d
	}
	d.Set, d.Kind, d.Title, d.Quote, d.URL, d.Note = true, s.Kind, s.Title, s.Quote, s.URL, s.Note
	if s.At != nil {
		d.At = model.FormatSourceTime(*s.At)
	}
	if s.Offset > 0 {
		d.Offset, d.OffsetSec = model.FormatOffset(s.Offset), s.Offset
	}
	return d
}

// sourceSafe is the render-time scheme check (https, http, obsidian). The
// source is validated on write too; this guards data stored by hand. A
// vault: source opens through the hub like a vault: link (HERO-123).
func sourceSafe(raw string) bool { return model.SafeLinkURL(raw) }

// sourceHref is the only place a source URL becomes a templ.SafeURL: the
// scheme is checked first, then the offset is applied (#t= or youtube t=),
// and the result is checked again, so a bug in the builder cannot produce an
// unsafe scheme. The fallback "#" is a third guard.
func sourceHref(taskID, raw string, offset int) templ.SafeURL {
	if !sourceSafe(raw) {
		return templ.SafeURL("#")
	}
	if vaultlink.IsRef(raw) {
		// The hub signs a short link to the vault's files-proxy; a position in
		// a vault file (a transcript) has no player to seek, so no offset.
		return linkHref(taskID, raw)
	}
	out := model.SourceLinkURL(strings.TrimSpace(raw), offset)
	if !sourceSafe(out) {
		return templ.SafeURL("#")
	}
	return templ.SafeURL(out)
}

// sourceChipClass colours the kind chip with the existing chip palette.
func sourceChipClass(kind string) string {
	switch kind {
	case model.SourceKindMeeting:
		return "t-chip t-c-violet"
	case model.SourceKindChat:
		return "t-chip t-c-pink"
	case model.SourceKindEmail:
		return "t-chip t-c-blue"
	case model.SourceKindCall:
		return "t-chip t-c-green"
	case model.SourceKindDoc:
		return "t-chip t-c-teal"
	default:
		return "t-chip t-s-out"
	}
}

// sourceKindLabel is the chip text; an empty or unknown stored kind reads "other".
func sourceKindLabel(kind string) string {
	if kind == "" {
		kind = model.SourceKindOther
	}
	return strings.ToUpper(kind)
}

// sourcePlayLabel is the text of the play link: "▶ at 01:13:15", or "▶ open"
// when there is no position.
func sourcePlayLabel(offset string) string {
	if offset == "" {
		return "▶ open"
	}
	return "▶ at " + offset
}
