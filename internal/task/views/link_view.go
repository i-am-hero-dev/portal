package views

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/a-h/templ"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/taskkey"
	"iamhero.dev/pkg/vaultlink"
)

// LinkItem is one row of the task Links panel. URL and Title are untrusted
// (agents write them): the template escapes both, and the URL becomes an href
// only when linkSafe says so.
type LinkItem struct {
	Index int // position in the stored list; the delete button sends it
	Kind  string
	Title string
	URL   string
	Note  string
	// Key is the normalised link key (model.LinkKey) and Shared how many
	// tasks have a link with that key, this one included. Shared above 1
	// shows the "≡ N tasks" action.
	Key    string
	Shared int
	// Pending is a vault: link an agent added and the owner has not
	// confirmed: agents cannot open it with vault_link until the owner
	// clicks CONFIRM (HERO-274).
	Pending bool
	// OthersVault is a vault: link another member added: the file is in their
	// vault, so it is shown but does not open.
	OthersVault bool
	// File is the stored copy of a repo file, for a link of kind file; nil for
	// any other link, and where nothing reads files.
	File *LinkedFile
}

// LinkPanelData feeds the Links panel.
type LinkPanelData struct {
	TaskID string
	Links  []LinkItem
}

// NewLinkPanelData converts a task's stored links for display to person.
func NewLinkPanelData(t *model.Task, person string) LinkPanelData {
	items := make([]LinkItem, 0, len(t.Links))
	for i, l := range t.Links {
		others := t.OtherVault(l.URL, l.ByPerson, person)
		items = append(items, LinkItem{
			Index: i, Kind: l.Kind, Title: l.Title, URL: l.URL, Note: l.Note, Key: l.Key,
			// Case-insensitive like the parser (VAULT:… is a vault link too; HERO-274 review).
			Pending:     l.ByAgent && vaultlink.IsRef(l.URL) && !others,
			OthersVault: others,
		})
	}
	return LinkPanelData{TaskID: t.ID.Hex(), Links: items}
}

// LinkKeys lists the distinct non-empty keys of the panel, the input of the
// one aggregate that counts shared links for all rows.
func (d LinkPanelData) LinkKeys() []string {
	seen := map[string]bool{}
	keys := make([]string, 0, len(d.Links))
	for _, l := range d.Links {
		if l.Key != "" && !seen[l.Key] {
			seen[l.Key] = true
			keys = append(keys, l.Key)
		}
	}
	return keys
}

// WithShared sets each row's Shared count from counts (key -> tasks).
func (d LinkPanelData) WithShared(counts map[string]int) LinkPanelData {
	for i := range d.Links {
		d.Links[i].Shared = counts[d.Links[i].Key]
	}
	return d
}

// linkSharedHref is the list page of the tasks sharing a link. The key is
// stored data, so it goes through QueryEscape; the path is a literal.
func linkSharedHref(key string) templ.SafeURL {
	return templ.SafeURL("/all?link=" + url.QueryEscape(key))
}

// linkSharedLabel reads "2 tasks" (the count includes this task).
func linkSharedLabel(n int) string { return strconv.Itoa(n) + " tasks" }

// linkSafe is the render-time scheme check (https, http, obsidian). Links are
// validated on write too; this guards data stored before that rule or by hand.
func linkSafe(raw string) bool { return model.SafeLinkURL(raw) }

// linkHref is the only place a link URL becomes a templ.SafeURL. Callers
// check linkSafe first; the fallback "#" is a second guard.
// A vault: link becomes the hub's open endpoint for this task, which signs
// a short link to the vault's files-proxy and redirects (HERO-122).
func linkHref(taskID, raw string) templ.SafeURL {
	if !linkSafe(raw) {
		return templ.SafeURL("#")
	}
	if vaultlink.IsRef(raw) {
		return templ.SafeURL("/vault/open?task=" + url.QueryEscape(taskID) + "&ref=" + url.QueryEscape(strings.TrimSpace(raw)))
	}
	return templ.SafeURL(strings.TrimSpace(raw))
}

// linkIsTask reports a checks link: its URL is the key of another task. The
// shape is checked again here, before it goes into a path.
func linkIsTask(l LinkItem) bool { //nolint:gocritic // templ passes the row by value
	return l.Kind == model.LinkChecks && taskkey.Valid(l.URL)
}

// linkTaskLabel is "DEMO-12", with the title when somebody gave one.
func linkTaskLabel(l LinkItem) string { //nolint:gocritic // templ passes the row by value
	return strings.TrimSpace(l.URL + " " + l.Title)
}

// linkExternal reports whether the link leaves the app in a new tab.
// obsidian:// opens the desktop app in place, so it gets no target.
func linkExternal(raw string) bool {
	return !strings.HasPrefix(strings.ToLower(strings.TrimSpace(raw)), "obsidian:")
}

// linkLabel is the text of the link: its title, or a short form of the URL
// (the vault file for obsidian://, host and path otherwise).
func linkLabel(l LinkItem) string {
	if l.Title != "" {
		return l.Title
	}
	if _, p, err := vaultlink.ParseRef(l.URL); err == nil {
		return p
	}
	if f, ok := linkedFile(l); ok {
		return pathTail(f.Path) + " @ " + f.SHA[:7]
	}
	u, err := url.Parse(strings.TrimSpace(l.URL))
	if err != nil {
		return l.URL
	}
	if f := u.Query().Get("file"); strings.EqualFold(u.Scheme, "obsidian") && f != "" {
		return f
	}
	if label := u.Host + strings.TrimRight(u.Path, "/"); label != "" {
		return label
	}
	return l.URL
}

// linkChipClass colours the kind chip with the existing chip palette.
func linkChipClass(kind string) string {
	switch kind {
	case model.LinkTranscript:
		return "t-chip t-c-violet"
	case model.LinkNote:
		return "t-chip t-c-teal"
	case model.LinkRepo:
		return "t-chip t-c-gray"
	case model.LinkPR:
		return "t-chip t-c-green"
	case model.LinkDoc, model.LinkFile:
		return "t-chip t-c-blue"
	case model.LinkSlack:
		return "t-chip t-c-pink"
	case model.LinkJira:
		return "t-chip t-c-yellow"
	default: // other, checks
		return "t-chip t-s-out"
	}
}

// linkKindLabel is the chip text; an empty or unknown stored kind reads "other".
func linkKindLabel(kind string) string {
	if kind == "" {
		kind = model.LinkOther
	}
	return strings.ToUpper(kind)
}

// linkDeletePath is the DELETE URL for one row. The task id is a hex id from
// the stored task; the index is a number.
func linkDeletePath(taskID string, index int) string {
	return "/tasks/" + url.PathEscape(taskID) + "/links/" + strconv.Itoa(index)
}

// domKey is an element id made of a text that may hold any character.
func domKey(prefix, text string) string {
	sum := sha256.Sum256([]byte(text))
	return fmt.Sprintf("%s-%x", prefix, sum[:8])
}

// linkDeleteVals carries the URL so the server can refuse to delete a row
// that moved since the page was rendered. JSON-encoded, never concatenated.
func linkDeleteVals(raw string) string {
	b, err := json.Marshal(map[string]string{"url": raw})
	if err != nil {
		return `{"url":""}`
	}
	return string(b)
}

// linkDeleteConfirm is the question before a link is removed.
func linkDeleteConfirm(l LinkItem) string { //nolint:gocritic // templ passes the row by value
	if l.OthersVault {
		return "Remove another member's vault link? You cannot add it back for them."
	}
	return "Remove this link?"
}

// linkConfirmPath is the CONFIRM action of a pending agent link (HERO-274);
// like delete it carries the URL, so a stale row cannot confirm another link.
func linkConfirmPath(taskID string, index int) string {
	return linkDeletePath(taskID, index) + "/confirm"
}
