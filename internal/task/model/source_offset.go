// Package model — source_offset.go parses and formats the position inside a
// recording and builds the "open at that moment" URL of a task source.
package model

import (
	"net/url"
	"strconv"
	"strings"

	"iamhero.dev/pkg/errx"
)

// ParseOffset reads a position in a recording and returns seconds. Accepted:
// "01:13:15" (h:mm:ss), "13:15" (m:ss, minutes may exceed 59), "75" (plain
// seconds) and "1h13m15s" (any subset of the h/m/s parts, in that order).
// Empty input means "no offset" and returns 0.
func ParseOffset(raw string) (int, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return 0, nil
	}
	bad := errx.Validation("offset must look like 01:13:15, 13:15, 75 or 1h13m15s")
	var sec int
	var err error
	switch {
	case strings.Contains(s, ":"):
		sec, err = parseClock(s)
	case strings.ContainsAny(s, "hms"):
		sec, err = parseUnits(s)
	default:
		sec, err = parseNum(s)
	}
	if err != nil {
		return 0, bad
	}
	if sec > MaxSourceOffset {
		return 0, errx.Validation("source offset must be between 0 and 100 hours")
	}
	return sec, nil
}

// parseNum reads a non-negative integer made of ASCII digits only (no sign,
// no spaces: strconv alone would accept "+5").
func parseNum(s string) (int, error) {
	if s == "" || len(s) > 9 {
		return 0, errx.Validation("not a number")
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, errx.Validation("not a number")
		}
	}
	return strconv.Atoi(s)
}

// parseClock reads "m:ss" or "h:mm:ss". Seconds must be below 60; so must
// minutes when hours are present.
func parseClock(s string) (int, error) {
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, errx.Validation("bad clock")
	}
	nums := make([]int, len(parts))
	for i, p := range parts {
		n, err := parseNum(p)
		if err != nil {
			return 0, err
		}
		nums[i] = n
	}
	last := len(nums) - 1
	if nums[last] > 59 || (len(nums) == 3 && nums[1] > 59) {
		return 0, errx.Validation("bad clock")
	}
	if len(nums) == 2 {
		return nums[0]*60 + nums[1], nil
	}
	return nums[0]*3600 + nums[1]*60 + nums[2], nil
}

// parseUnits reads "1h13m15s", "13m15s", "45s": each unit at most once, in
// h, m, s order, at least one present.
func parseUnits(s string) (int, error) {
	total, rest := 0, s
	for _, u := range []struct {
		suffix string
		mult   int
	}{{"h", 3600}, {"m", 60}, {"s", 1}} {
		i := strings.Index(rest, u.suffix)
		if i < 0 {
			continue
		}
		n, err := parseNum(rest[:i])
		if err != nil {
			return 0, err
		}
		total += n * u.mult
		rest = rest[i+1:]
	}
	if rest != "" {
		return 0, errx.Validation("trailing text")
	}
	return total, nil
}

// FormatOffset renders seconds as "01:13:15" (with hours) or "13:15".
func FormatOffset(sec int) string {
	h, m, s := sec/3600, sec%3600/60, sec%60
	pad := func(n int) string {
		if n < 10 {
			return "0" + strconv.Itoa(n)
		}
		return strconv.Itoa(n)
	}
	if h > 0 {
		return pad(h) + ":" + pad(m) + ":" + pad(s)
	}
	return pad(m) + ":" + pad(s)
}

// SourceLinkURL returns raw with the offset applied so the link opens the
// recording at that moment: YouTube hosts take "t=<seconds>" in the query,
// every other http(s) URL gets a "#t=<seconds>" media fragment, obsidian://
// links (and offset 0, and unparsable input) stay as they are.
func SourceLinkURL(raw string, offset int) string {
	if offset <= 0 {
		return raw
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return raw
	}
	switch strings.ToLower(u.Scheme) {
	case "https", "http":
	default:
		return raw
	}
	t := strconv.Itoa(offset)
	if isYouTubeHost(u.Hostname()) {
		q := u.Query()
		q.Set("t", t)
		u.RawQuery = q.Encode()
		return u.String()
	}
	u.Fragment = "t=" + t
	return u.String()
}

// isYouTubeHost matches youtube.com, youtu.be and their subdomains.
func isYouTubeHost(host string) bool {
	h := strings.ToLower(host)
	for _, d := range []string{"youtube.com", "youtu.be"} {
		if h == d || strings.HasSuffix(h, "."+d) {
			return true
		}
	}
	return false
}
