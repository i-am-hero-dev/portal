package views

import (
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/a-h/templ"

	"iamhero.dev/pkg/vaultlink"
)

// Media file endings the browser can play in an <audio> or <video> element.
// Only a direct link to such a file gets the inline player: a page (YouTube,
// a meeting recorder) cannot be embedded under the hub's CSP and keeps the
// ▶ link alone.
var (
	audioExt = map[string]bool{".mp3": true, ".m4a": true, ".wav": true, ".ogg": true, ".oga": true, ".opus": true, ".aac": true, ".flac": true}
	videoExt = map[string]bool{".mp4": true, ".m4v": true, ".webm": true, ".mov": true, ".ogv": true}
)

// sourceMedia says which player a source URL gets: "audio", "video" or ""
// (no inline player). The URL must already be a safe link (https or a
// vault: file); the ending is read from the path, so a query string or a
// #t= fragment does not hide it.
func sourceMedia(raw string) string {
	raw = strings.TrimSpace(raw)
	if !sourceSafe(raw) {
		return ""
	}
	var p string
	if _, vp, err := vaultlink.ParseRef(raw); err == nil {
		p = vp
	} else {
		u, err := url.Parse(raw)
		if err != nil || !strings.EqualFold(u.Scheme, "https") {
			return ""
		}
		p = u.Path
	}
	ext := strings.ToLower(path.Ext(p))
	switch {
	case audioExt[ext]:
		return "audio"
	case videoExt[ext]:
		return "video"
	default:
		return ""
	}
}

// sourceMediaSrc is the player's src: the same checked href as the ▶ link,
// with a media fragment (#t=N) so the player starts at the source's
// position. A vault file goes through the hub's signed /vault/open link,
// which keeps no fragment of its own, so the fragment is added here.
func sourceMediaSrc(taskID, raw string, offset int) string {
	href := string(sourceHref(taskID, raw, offset))
	if href == "#" {
		return ""
	}
	if offset > 0 && !strings.Contains(href, "#") {
		href += "#t=" + strconv.Itoa(offset)
	}
	return href
}

// mediaSrcAttr wraps the src for templ; the value comes from sourceHref,
// which already checked the scheme.
func mediaSrcAttr(taskID, raw string, offset int) templ.Attributes {
	return templ.Attributes{"src": sourceMediaSrc(taskID, raw, offset)}
}

// mediaLabel names the player for screen readers after the source.
func mediaLabel(title string) string {
	if title == "" {
		return "Recording"
	}
	return "Recording: " + title
}

// mediaOpenLabel is the link next to an inline player: it opens the file in
// a new tab, so it does not say ▶ (the player below is the "play here").
func mediaOpenLabel(offset string) string {
	if offset == "" {
		return "open ↗"
	}
	return offset + " · open ↗"
}
