// Package useragent turns a User-Agent header into a short label such as
// "Chrome on macOS" for the sessions list and the device approval page.
//
// The label is built only from fixed words below, never from the header
// itself, so a hostile User-Agent cannot put text of its own on a page that
// a signed-in person reads before they approve a sign-in.
package useragent

import "strings"

// browsers are checked in order: Edge, Opera and Chrome all contain
// "Chrome", and Chrome contains "Safari", so the more specific name goes first.
var browsers = []struct{ token, name string }{
	{"Edg/", "Edge"}, {"OPR/", "Opera"}, {"Firefox/", "Firefox"},
	{"Chrome/", "Chrome"}, {"CriOS/", "Chrome"}, {"Safari/", "Safari"},
}

// systems are checked in order: iPhone and Android UAs also mention
// "Mac OS X" and "Linux".
var systems = []struct{ token, name string }{
	{"iPhone", "iOS"}, {"iPad", "iOS"}, {"Android", "Android"},
	{"Windows", "Windows"}, {"Mac OS X", "macOS"}, {"CrOS", "ChromeOS"}, {"Linux", "Linux"},
}

// Label returns "<browser> on <system>", or "Unknown device" when neither
// is recognised (curl, bots, an empty header).
func Label(ua string) string {
	browser, system := "", ""
	for _, b := range browsers {
		if strings.Contains(ua, b.token) {
			browser = b.name
			break
		}
	}
	for _, s := range systems {
		if strings.Contains(ua, s.token) {
			system = s.name
			break
		}
	}
	switch {
	case browser != "" && system != "":
		return browser + " on " + system
	case browser != "":
		return browser
	case system != "":
		return "Browser on " + system
	}
	return "Unknown device"
}
