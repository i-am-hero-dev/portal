package model

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/errx"
)

const testURL = "https://a.b"

func TestNormalizeLinks_AcceptsAllowedSchemes(t *testing.T) {
	in := []Link{
		{Kind: "TRANSCRIPT", Title: "  Standup  ", URL: "obsidian://open?vault=notes&file=meetings%2F2026-11-26", Note: " read first "},
		{Kind: "pr", URL: "https://github.com/a/b/pull/7"},
		{URL: "  http://example.com/x  "},
		{URL: "OBSIDIAN://open?vault=v&file=f"},
	}
	got, err := NormalizeLinks(in)
	require.NoError(t, err)
	require.Len(t, got, 4)
	assert.Equal(t, Link{Kind: LinkTranscript, Title: "Standup", URL: in[0].URL, Note: "read first", Key: LinkKey(in[0].URL)}, got[0])
	assert.Equal(t, LinkPR, got[1].Kind)
	assert.Equal(t, LinkOther, got[2].Kind, "empty kind defaults to other")
	assert.Equal(t, "http://example.com/x", got[2].URL, "url is trimmed")
}

func TestNormalizeLinks_EmptyIsNil(t *testing.T) {
	got, err := NormalizeLinks([]Link{})
	require.NoError(t, err)
	assert.Nil(t, got)
}

func TestNormalizeLinks_RejectsBadURLs(t *testing.T) {
	bad := []string{
		"", "   ", "javascript:alert(1)", "JAVASCRIPT:alert(1)", "  JavaScript:alert(1)",
		"data:text/html,<script>alert(1)</script>", "file:///etc/passwd", "vbscript:msgbox(1)",
		"/relative/path", "example.com/page", "java\tscript:alert(1)", "https://", "ftp://example.com/x",
		"https://exa\nmple.com",
	}
	for _, u := range bad {
		_, err := NormalizeLinks([]Link{{URL: u}})
		require.Error(t, err, "%q", u)
		assert.Equal(t, http.StatusUnprocessableEntity, errx.HTTPStatus(err), "%q", u)
	}
}

func TestNormalizeLinks_Limits(t *testing.T) {
	tests := []struct {
		name string
		link Link
		ok   bool
	}{
		{"title at limit", Link{Title: strings.Repeat("я", MaxLinkTitleLen), URL: testURL}, true},
		{"title too long", Link{Title: strings.Repeat("a", MaxLinkTitleLen+1), URL: testURL}, false},
		{"note at limit", Link{Note: strings.Repeat("a", MaxLinkNoteLen), URL: testURL}, true},
		{"note too long", Link{Note: strings.Repeat("a", MaxLinkNoteLen+1), URL: testURL}, false},
		{"url too long", Link{URL: "https://a.b/" + strings.Repeat("a", MaxLinkURLLen)}, false},
		{"unknown kind", Link{Kind: "video", URL: testURL}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NormalizeLinks([]Link{tt.link})
			if tt.ok {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Equal(t, http.StatusUnprocessableEntity, errx.HTTPStatus(err))
		})
	}
}

func TestNormalizeLinks_MaxCount(t *testing.T) {
	links := make([]Link, MaxLinksPerTask)
	for i := range links {
		links[i] = Link{URL: testURL}
	}
	_, err := NormalizeLinks(links)
	require.NoError(t, err)
	_, err = NormalizeLinks(append(links, Link{URL: testURL}))
	require.Error(t, err)
}

func TestSafeLinkURL(t *testing.T) {
	assert.True(t, SafeLinkURL("obsidian://open?vault=v&file=f"))
	assert.False(t, SafeLinkURL("obsidian://open?vault=v"), "file is required")
	assert.False(t, SafeLinkURL("obsidian://new?vault=v&file=f&content=x"), "only the open action")
	assert.False(t, SafeLinkURL("obsidian://hook-get-address"))
	assert.True(t, SafeLinkURL("HTTPS://example.com"))
	assert.False(t, SafeLinkURL(" javascript:alert(1)"))
	assert.False(t, SafeLinkURL(""))
}
