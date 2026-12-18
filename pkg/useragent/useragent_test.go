package useragent

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLabel(t *testing.T) {
	cases := map[string]struct{ ua, want string }{
		"chrome mac":  {"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36", "Chrome on macOS"},
		"edge win":    {"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/120.0 Safari/537.36 Edg/120.0", "Edge on Windows"},
		"safari ios":  {"Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Version/17.0 Mobile/15E148 Safari/604.1", "Safari on iOS"},
		"firefox lin": {"Mozilla/5.0 (X11; Linux x86_64; rv:120.0) Gecko/20100101 Firefox/120.0", "Firefox on Linux"},
		"curl":        {"curl/8.4.0", "Unknown device"},
		"empty":       {"", "Unknown device"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) { require.Equal(t, tc.want, Label(tc.ua)) })
	}
}

// The label is built from fixed words only, so a hostile header cannot
// reach the page through it.
func TestLabel_NeverEchoesInput(t *testing.T) {
	got := Label(`<img src=x onerror=alert(1)>`)
	require.Equal(t, "Unknown device", got)
}
