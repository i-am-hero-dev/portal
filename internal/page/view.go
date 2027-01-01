package page

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"iamhero.dev/internal/billing/model"
)

// WrapperView is the data of the read-only wrapper (wrapper.templ).
type WrapperView struct {
	Title string
	// FramePath is the path of the page itself, framed from the same origin.
	FramePath string
	// Public selects the strip of a public page (no task, no read-only note).
	Public bool
	// AbuseContact is an e-mail address shown on a public page's strip; empty hides it.
	AbuseContact string
	// Old is set when an earlier version is shown.
	Old OldNote
}

// OldNote says that one version is shown read-only and where the page is as it
// is now; the zero value means the page itself is shown.
type OldNote struct {
	Version, Newest int
	NewestPath      string
}

func oldNote(p *Page, newestPath string) OldNote {
	if !p.Old {
		return OldNote{}
	}
	return OldNote{Version: p.Version, Newest: p.Newest, NewestPath: newestPath}
}

// PanelView is the data of the task page's Pages panel.
type PanelView struct {
	TaskID string
	// TaskKey builds the ↗ OPEN link to the full-size view on the hub
	// (/t/<key>/pages/<id>), where answers are saved like in the panel.
	TaskKey string
	Items   []PanelItem
	// Usage is the storage line of the account ("12 of 500 MB used"), empty when unknown.
	Usage string
	// UsageShort is the phone form ("412 / 500 MB"); the header has no room for the sentence there.
	UsageShort string
}

// FullView is the data of the full-size view of one page on the hub
// (/t/<key>/pages/<id>): the same sandboxed frame as in the panel, at the
// height of the window, so a long page can be filled in with answers saved.
type FullView struct {
	Title   string
	TaskKey string
	PageID  string
	Src     string // the page's own address on the pages host, the frame src
	Version int    // the page version the frame shows; saves send it back
	Old     OldNote
}

// PanelItem is one row of the panel.
type PanelItem struct {
	ID        string
	Title     string
	Author    string
	Size      string
	When      string
	PublicURL string // https://iamhero.page/q/<slug>: the read-only address COPY copies for sharing
	Disabled  bool   // switched off by the operator: the address answers not found
	Version   int
	// Versions are the readable versions, the newest first; nil when there is only one.
	Versions []PanelVersion
}

// PanelVersion is one line of a page's versions fold.
type PanelVersion struct {
	Number int
	Title  string // only when it is not the page's title now
	Author string
	Size   string
	When   string // YYYY-MM-DD HH:MM, UTC
	Newest bool
}

// panelVersions lists the readable versions of p, the newest first.
func panelVersions(p *Page) []PanelVersion {
	all := p.AllVersions()
	if len(all) < 2 {
		return nil
	}
	out := make([]PanelVersion, 0, len(all))
	for i := len(all) - 1; i >= 0; i-- {
		v := &all[i]
		row := PanelVersion{Number: v.Number, Author: nameOf(v.By), Size: sizeLabel(v.Size), When: v.At.UTC().Format("2006-01-02 15:04"), Newest: v.Number == p.Version}
		if v.Title != p.Title {
			row.Title = v.Title
		}
		out = append(out, row)
	}
	return out
}

// path is where this version opens on the hub, read-only.
func (v PanelVersion) path(taskKey, pageID string) string {
	return fullPath(taskKey, pageID) + "?v=" + strconv.Itoa(v.Number)
}

// openLabel names the version's link for a screen reader.
func (v PanelVersion) openLabel(page string) string {
	if v.Newest {
		return fmt.Sprintf("Open version %d of %s, the newest, read-only", v.Number, page)
	}
	return fmt.Sprintf("Open version %d of %s, read-only", v.Number, page)
}

// taskPath is the task page of a key, fullPath the full-size view of one of
// its pages. The key comes from the task store and the id is hex, but both are
// escaped anyway before they become a path.
func taskPath(key string) string { return "/t/" + url.PathEscape(key) }

func fullPath(key, pageID string) string {
	return taskPath(key) + "/pages/" + url.PathEscape(pageID)
}

// storageLine words the account's storage use: files on tasks and pages share
// one cap, so the panel names both.
func storageShort(usedMB int64, maxMB int) string {
	if maxMB == model.Unlimited {
		return fmt.Sprintf("%d MB", usedMB)
	}
	return fmt.Sprintf("%d / %d MB", usedMB, maxMB)
}

func storageLine(usedMB int64, maxMB int) string {
	if maxMB == model.Unlimited {
		return fmt.Sprintf("%d MB used by files and pages", usedMB)
	}
	return fmt.Sprintf("%d of %d MB used by files and pages", usedMB, maxMB)
}

// sizeLabel shows a byte count as KB or MB.
func sizeLabel(n int) string {
	if n >= 1<<20 {
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d KB", (n+1023)/1024)
}

// httpsURL returns raw only when it is an http(s) URL, else "": the one gate
// before a URL reaches an href or an iframe src (templ.SafeURL is used only
// on its result).
func httpsURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return ""
	}
	return strings.TrimSpace(raw)
}

// PublicView is the data of the public pages list.
type PublicView struct {
	Items []PublicItem
	// Swap marks a list that replaces the one on the page (hx-swap-oob).
	Swap                bool
	CopySource, CopyJob string
}

// url is where the live list comes from; the page just made stays marked.
func (v PublicView) url() string {
	for _, it := range v.Items {
		if it.New {
			return "/settings/pages?new=" + it.ID
		}
	}
	return "/settings/pages"
}

// PublicItem is one row of the public pages list.
type PublicItem struct {
	ID        string
	Title     string
	Size      string
	When      string // YYYY-MM-DD
	PublicURL string // https://iamhero.page/p/<slug>
	New       bool   // just made by SHARE: marked in the list
	Disabled  bool   // switched off by the operator: the address answers not found
}

// answerKind labels a line of the answer log: the first value of a field or a
// change of one.
func answerKind(it AnswerLogItem) string {
	if it.Created {
		return "NEW"
	}
	return "CHANGED"
}

// answerKindHint explains the chip of an answer-log line.
func answerKindHint(it AnswerLogItem) string {
	if it.Created {
		return "first value of this field"
	}
	return "replaced an earlier value"
}

// countLabel is the number shown next to the answer log heading.
func countLabel(n int) string {
	if n >= AnswerLogLimit {
		return fmt.Sprintf("last %d", n)
	}
	return fmt.Sprint(n)
}
