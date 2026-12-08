package views

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"

	"github.com/a-h/templ"

	"iamhero.dev/internal/task/model"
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
}

// LinkPanelData feeds the Links panel.
type LinkPanelData struct {
	TaskID string
	Links  []LinkItem
}

// NewLinkPanelData converts a task's stored links for display.
func NewLinkPanelData(taskID string, links []model.Link) LinkPanelData {
	items := make([]LinkItem, 0, len(links))
	for i, l := range links {
		items = append(items, LinkItem{
			Index: i, Kind: l.Kind, Title: l.Title, URL: l.URL, Note: l.Note, Key: l.Key,
			// Case-insensitive like the parser (VAULT:… is a vault link too; HERO-274 review).
			Pending: l.ByAgent && vaultlink.IsRef(l.URL),
		})
	}
	return LinkPanelData{TaskID: taskID, Links: items}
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
	case model.LinkDoc:
		return "t-chip t-c-blue"
	case model.LinkSlack:
		return "t-chip t-c-pink"
	case model.LinkJira:
		return "t-chip t-c-yellow"
	default:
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

// linkDeleteVals carries the URL so the server can refuse to delete a row
// that moved since the page was rendered. JSON-encoded, never concatenated.
func linkDeleteVals(raw string) string {
	b, err := json.Marshal(map[string]string{"url": raw})
	if err != nil {
		return `{"url":""}`
	}
	return string(b)
}

// linkConfirmPath is the CONFIRM action of a pending agent link (HERO-274);
// like delete it carries the URL, so a stale row cannot confirm another link.
func linkConfirmPath(taskID string, index int) string {
	return linkDeletePath(taskID, index) + "/confirm"
}
