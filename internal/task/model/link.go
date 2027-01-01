// Package model — link.go defines the structured links of a task: where the
// task came from and what to read before starting it (a meeting transcript,
// an Obsidian note, a PR, a Slack thread). Links are an embedded array in the
// task document and are replaced as a whole list, like dependencies.
package model

import (
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/taskkey"
	"iamhero.dev/pkg/vaultlink"
)

// Link kinds. An empty kind is stored as LinkOther.
const (
	LinkTranscript = "transcript"
	LinkNote       = "note"
	LinkRepo       = "repo"
	LinkPR         = "pr"
	LinkDoc        = "doc"
	LinkSlack      = "slack"
	LinkJira       = "jira"
	// LinkChecks points at another task: this one checks what that one built.
	// Its URL is the key of that task (checks.go).
	LinkChecks = "checks"
	// LinkFile is a file of a GitHub repo at a commit (link_file.go).
	LinkFile  = "file"
	LinkOther = "other"
)

// LinkKinds lists every valid kind in display order (form select, errors).
var LinkKinds = []string{LinkTranscript, LinkNote, LinkRepo, LinkPR, LinkDoc, LinkSlack, LinkJira, LinkFile, LinkChecks, LinkOther}

// Limits that keep a task document small and a link row readable.
const (
	MaxLinksPerTask = 20
	MaxLinkTitleLen = 200
	MaxLinkNoteLen  = 500
	MaxLinkURLLen   = 2000
)

// Link points from a task to a place worth reading. Unlike Reference (a
// Jira/GitHub issue the task is synced with) a link carries a human title
// and note, and may be an obsidian:// URL into the owner's vault.
type Link struct {
	Kind  string `bson:"kind,omitempty"  json:"kind,omitempty"`
	Title string `bson:"title,omitempty" json:"title,omitempty"`
	URL   string `bson:"url"             json:"url"`
	Note  string `bson:"note,omitempty"  json:"note,omitempty"`
	// Scenarios are the ids of the scenarios of the checked task that this one answers,
	// kind checks only.
	Scenarios []string `bson:"scenarios,omitempty" json:"scenarios,omitempty"`
	// Key is LinkKey(URL), computed on write (NormalizeLinks) and indexed so
	// "tasks sharing this link" is one equality lookup. Never accepted from
	// input and never returned in JSON: it is derived data.
	Key string `bson:"key,omitempty" json:"-"`
	// ByAgent is set by the service when an agent or the system added the
	// link (not a person). Only the person's vault: links may be opened by
	// the vault_link MCP tool, so an agent cannot add a link to an arbitrary
	// vault file and then read it (HERO-264). Never accepted from input
	// (normalizeLink builds a fresh Link) and never returned in JSON. Links
	// stored before this field existed read as human-added.
	ByAgent bool `bson:"byAgent,omitempty" json:"-"`
	// ByPerson is the person behind the request that added the link (for an
	// agent, the maker of its key). It says whose vault a vault: link names;
	// see Task.VaultRefOf. Set by the service, never accepted from input and
	// never returned in JSON.
	ByPerson string `bson:"byPerson,omitempty" json:"-"`
}

// ParseLinkURL trims raw and returns it with its parsed form when the scheme
// is https, http or obsidian, or it is a vault:<vault>/<path> file link. Everything else (javascript:, data:, file:,
// vbscript:, relative URLs) is rejected: the value ends up in an href, so the
// scheme is the security boundary. The scheme match is case-insensitive
// because browsers treat "JavaScript:" as javascript:.
func ParseLinkURL(raw string) (string, *url.URL, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil, errx.Validation("url is required")
	}
	if utf8.RuneCountInString(s) > MaxLinkURLLen {
		return "", nil, errx.Validation("url must be 2000 characters or less")
	}
	for _, r := range s {
		// Control characters (tab/newline inside "java\tscript:") are how
		// scheme filters get bypassed; no real link contains them.
		if r < 0x20 || r == 0x7f {
			return "", nil, errx.Validation("url must not contain control characters")
		}
	}
	if vaultlink.IsRef(s) {
		// vault:<vault>/<path> (HERO-117) is not a URL a browser follows: the
		// view turns it into the hub's open endpoint, which signs a link.
		if _, _, err := vaultlink.ParseRef(s); err != nil {
			return "", nil, errx.Validation(err.Error())
		}
		return s, &url.URL{Scheme: "vault", Opaque: s[len(vaultlink.RefScheme):]}, nil
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", nil, errx.Validation("url is not a valid URL: " + err.Error())
	}
	switch strings.ToLower(u.Scheme) {
	case "https", "http", "obsidian":
	default:
		return "", nil, errx.Validation("url must start with https://, http://, obsidian:// or vault:")
	}
	if strings.EqualFold(u.Scheme, "obsidian") {
		// Only obsidian://open?vault=V&file=F: other actions (new, daily,
		// hook-get-address…) write into the owner's vault when clicked.
		q := u.Query()
		if u.Host != "open" || q.Get("vault") == "" || q.Get("file") == "" {
			return "", nil, errx.Validation("obsidian links must be obsidian://open?vault=…&file=…")
		}
	}
	if u.Host == "" {
		return "", nil, errx.Validation("url must include a host, e.g. https://example.com/page")
	}
	return s, u, nil
}

// SafeLinkURL reports whether raw may be used as an href. Views call it at
// render time as the second check: stored data may predate validation.
func SafeLinkURL(raw string) bool {
	_, _, err := ParseLinkURL(raw)
	return err == nil
}

// NormalizeLinks validates a proposed link list and returns it cleaned
// (trimmed, kind lower-cased, empty kind = other). Returns nil for an empty
// list so a cleared field is omitted from the document.
func NormalizeLinks(in []Link) ([]Link, error) {
	if len(in) > MaxLinksPerTask {
		return nil, errx.Validation("a task can have at most 20 links")
	}
	if len(in) == 0 {
		return nil, nil
	}
	out := make([]Link, 0, len(in))
	for i, l := range in {
		clean, err := normalizeLink(l)
		if err != nil {
			return nil, linkErr(i, len(in), err)
		}
		out = append(out, clean)
	}
	return out, nil
}

// normalizeLink validates one link.
func normalizeLink(l Link) (Link, error) {
	kind := strings.ToLower(strings.TrimSpace(l.Kind))
	if kind == "" {
		kind = LinkOther
	}
	if !isLinkKind(kind) {
		return Link{}, errx.Validation("kind must be one of " + strings.Join(LinkKinds, ", "))
	}
	title, note := strings.TrimSpace(l.Title), strings.TrimSpace(l.Note)
	if utf8.RuneCountInString(title) > MaxLinkTitleLen {
		return Link{}, errx.Validation("title must be 200 characters or less")
	}
	if utf8.RuneCountInString(note) > MaxLinkNoteLen {
		return Link{}, errx.Validation("note must be 500 characters or less")
	}
	if kind == LinkChecks {
		ref := strings.TrimSpace(l.URL)
		if ref == "" || utf8.RuneCountInString(ref) > MaxLinkURLLen {
			return Link{}, errChecksURL
		}
		ids, err := cleanScenarios(l.Scenarios)
		if err != nil {
			return Link{}, err
		}
		return Link{Kind: kind, Title: title, URL: ref, Note: note, Scenarios: ids}, nil // the service resolves URL and Key
	}
	if len(l.Scenarios) > 0 {
		return Link{}, errx.Validation("scenarios are only for a link of kind checks")
	}
	if _, isKey := taskkey.Normalize(l.URL); isKey {
		return Link{}, errx.Validation("a task key is a link only with kind checks (this task checks that one)")
	}
	raw, _, err := ParseLinkURL(l.URL)
	if err != nil {
		return Link{}, err
	}
	return Link{Kind: kind, Title: title, URL: raw, Note: note, Key: LinkKey(raw)}, nil
}

func isLinkKind(k string) bool {
	for _, v := range LinkKinds {
		if v == k {
			return true
		}
	}
	return false
}

// linkErr names the failing link by position when the list has several, so
// an agent sending ten links learns which one to fix; a single link needs no
// prefix.
func linkErr(i, total int, err error) error {
	if total == 1 {
		return errx.Validation(err.Error())
	}
	return errx.Validation("link " + strconv.Itoa(i+1) + ": " + err.Error())
}
