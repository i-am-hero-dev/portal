package page

import (
	"fmt"
	"net/url"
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
type PublicView struct{ Items []PublicItem }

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
