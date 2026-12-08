package model

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/errx"
)

func TestParseOffset(t *testing.T) {
	cases := []struct {
		in   string
		want int
		bad  bool
	}{
		{"01:13:15", 4395, false},
		{"1:13:15", 4395, false},
		{"13:15", 795, false},
		{"75:30", 4530, false}, // minutes may exceed 59 without hours
		{"75", 75, false},
		{"0", 0, false},
		{" 75 ", 75, false},
		{"1h13m15s", 4395, false},
		{"1H13M15S", 4395, false},
		{"13m15s", 795, false},
		{"2h", 7200, false},
		{"45s", 45, false},
		{"", 0, false},
		{"abc", 0, true},
		{"-5", 0, true},
		{"+5", 0, true},
		{"1.5", 0, true},
		{"13:75", 0, true},
		{"01:75:00", 0, true},
		{"1:2:3:4", 0, true},
		{":30", 0, true},
		{"13:", 0, true},
		{"1m2h", 0, true},
		{"1h 13m", 0, true},
		{"1hx", 0, true},
		{"h", 0, true},
		{"101:00:00", 0, true},
		{"999999999999", 0, true},
	}
	for _, c := range cases {
		got, err := ParseOffset(c.in)
		if c.bad {
			require.Error(t, err, c.in)
			requireValidationErr(t, err)
			continue
		}
		require.NoError(t, err, c.in)
		assert.Equal(t, c.want, got, c.in)
	}
}

func TestFormatOffset(t *testing.T) {
	assert.Equal(t, "01:13:15", FormatOffset(4395))
	assert.Equal(t, "13:15", FormatOffset(795))
	assert.Equal(t, "00:05", FormatOffset(5))
}

func TestSourceLinkURL(t *testing.T) {
	cases := []struct {
		name, raw string
		offset    int
		want      string
	}{
		{"http", "https://example.com/rec.mp4", 4395, "https://example.com/rec.mp4#t=4395"},
		{"http replaces fragment", "https://example.com/rec.mp4#old", 60, "https://example.com/rec.mp4#t=60"},
		{"youtube", "https://www.youtube.com/watch?v=abc", 4395, "https://www.youtube.com/watch?t=4395&v=abc"},
		{"youtube replaces t", "https://youtube.com/watch?v=abc&t=5", 9, "https://youtube.com/watch?t=9&v=abc"},
		{"youtu.be", "https://youtu.be/abc", 75, "https://youtu.be/abc?t=75"},
		{"lookalike host is not youtube", "https://notyoutube.com/x", 5, "https://notyoutube.com/x#t=5"},
		{"obsidian as is", "obsidian://open?vault=v&file=m", 4395, "obsidian://open?vault=v&file=m"},
		{"no offset", "https://example.com/rec.mp4", 0, "https://example.com/rec.mp4"},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, SourceLinkURL(c.raw, c.offset), c.name)
	}
}

func TestNormalizeSource(t *testing.T) {
	at := time.Date(2026, 11, 26, 10, 0, 0, 0, time.FixedZone("x", 3600))
	got, err := NormalizeSource(&Source{Kind: " Meeting ", Title: " Sync ", At: &at, Offset: 4395, Quote: " q ", URL: " https://a.example/r "})
	require.NoError(t, err)
	assert.Equal(t, "meeting", got.Kind)
	assert.Equal(t, "Sync", got.Title)
	assert.Equal(t, "q", got.Quote)
	assert.Equal(t, "https://a.example/r", got.URL)
	assert.Equal(t, time.UTC, got.At.Location())

	got, err = NormalizeSource(&Source{Title: "x"})
	require.NoError(t, err)
	assert.Equal(t, SourceKindOther, got.Kind, "empty kind is other")

	got, err = NormalizeSource(nil)
	require.NoError(t, err)
	assert.Nil(t, got)

	long := func(n int) string { return strings.Repeat("я", n) }
	bad := map[string]*Source{
		"kind":          {Kind: "tweet", Title: "x"},
		"empty":         {Kind: "meeting"},
		"title limit":   {Title: long(201)},
		"quote limit":   {Quote: long(1001)},
		"note limit":    {Title: "x", Note: long(501)},
		"negative":      {Title: "x", Offset: -1},
		"too far":       {Title: "x", Offset: MaxSourceOffset + 1},
		"javascript":    {URL: "javascript:alert(1)"},
		"JAVASCRIPT":    {URL: "JAVASCRIPT:alert(1)"},
		"data":          {URL: "data:text/html,x"},
		"file":          {URL: "file:///etc/passwd"},
		"relative":      {URL: "/x"},
		"control chars": {URL: "java\tscript:alert(1)"},
	}
	for name, s := range bad {
		_, nerr := NormalizeSource(s)
		require.Error(t, nerr, name)
		requireValidationErr(t, nerr)
	}
	_, err = NormalizeSource(&Source{Title: long(200), Quote: long(1000), Note: long(500)})
	require.NoError(t, err, "limits are inclusive")
}

func TestParseSourceTime(t *testing.T) {
	got, err := ParseSourceTime("2026-11-26")
	require.NoError(t, err)
	assert.Equal(t, "2026-11-26", FormatSourceTime(*got))
	got, err = ParseSourceTime("2026-11-26T14:05")
	require.NoError(t, err)
	assert.Equal(t, "2026-11-26 14:05", FormatSourceTime(*got))
	got, err = ParseSourceTime("2026-11-26 14:05")
	require.NoError(t, err)
	assert.Equal(t, "2026-11-26 14:05", FormatSourceTime(*got))
	got, err = ParseSourceTime("2026-11-26T14:05:00+02:00")
	require.NoError(t, err)
	assert.Equal(t, "2026-11-26 12:05", FormatSourceTime(*got))
	got, err = ParseSourceTime("")
	require.NoError(t, err)
	assert.Nil(t, got)
	_, err = ParseSourceTime("yesterday")
	require.Error(t, err)
}

func TestDiffSource(t *testing.T) {
	now := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
	a := &Source{Title: "A", Kind: "meeting"}
	assert.Nil(t, DiffSource(nil, nil, "you", now))
	assert.Nil(t, DiffSource(a, &Source{Title: "A", Kind: "meeting"}, "you", now), "same source logs nothing")
	set := DiffSource(nil, a, "you", now)
	require.Len(t, set, 1)
	assert.True(t, set[0].Source)
	assert.False(t, set[0].Removed)
	cleared := DiffSource(a, nil, "you", now)
	require.Len(t, cleared, 1)
	assert.True(t, cleared[0].Removed)
	assert.Equal(t, "A", cleared[0].Label)
	assert.Len(t, DiffSource(a, &Source{Title: "B", Kind: "meeting"}, "you", now), 1)
}

// requireValidationErr asserts the error is an errx validation error (422).
func requireValidationErr(t *testing.T, err error) {
	t.Helper()
	var de *errx.Error
	require.ErrorAs(t, err, &de)
	assert.Equal(t, errx.KindValidation, de.Kind())
}
