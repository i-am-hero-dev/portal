package runsays

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
)

func sha(c string) string { return strings.Repeat(c, 40) }

func TestTold(t *testing.T) {
	for name, tc := range map[string]struct {
		message string
		known   bool
	}{
		"two commits":         {sha("a") + " " + sha("b"), true},
		"nothing":             {"", false},
		"one commit":          {sha("a"), false},
		"one too short":       {sha("a") + " " + sha("b")[1:], false},
		"one too long":        {sha("a") + " " + sha("b") + "b", false},
		"large letters":       {sha("A") + " " + sha("b"), false},
		"three of them":       {sha("a") + " " + sha("b") + " " + sha("c"), false},
		"a link in its place": {"https://example.com x", false},
	} {
		s := Told([]Annotation{{Title: "other", Message: "x"}, {Title: TestedTitle, Message: tc.message}})
		assert.Equal(t, tc.known, s.Base == sha("a") && s.Tested == sha("b"), name)
		assert.Equal(t, tc.known, s.Base+s.Tested != "", name)
		assert.Empty(t, s.Failed+s.Error, name)
	}
	s := Told([]Annotation{{Title: FailedTitle, Message: "TestExport in acme.example/shop\nexport_test.go:12:\n\twant 2"}})
	assert.Equal(t, "TestExport in acme.example/shop", s.Failed)
	assert.Equal(t, "export_test.go:12: want 2", s.Error)
}

func TestTold_OthersAndServers(t *testing.T) {
	many := strings.Repeat("TestA\n", MaxOthers+5)
	for name, tc := range map[string]struct {
		others, missing string
		want            Said
	}{
		"nothing":                {"", "", Said{}},
		"both":                   {"2\nTestB in acme.example/a\nTestC", "mongo", Said{Others: []string{"TestB in acme.example/a", "TestC"}, Missing: []string{"MongoDB"}}},
		"more than are named":    {"12\nTestB", "redis mongo mongo", Said{Others: []string{"TestB"}, More: 11, Missing: []string{"MongoDB", "Redis"}}},
		"more names than failed": {"1\nTestB\nTestC", "", Said{Others: []string{"TestB"}}},
		"too many names":         {"15\n" + many, "", Said{Others: strings.Fields(strings.Repeat("TestA ", MaxOthers)), More: 5}},
		"no number":              {"TestB\nTestC", "", Said{}},
		"a number below one":     {"-3\nTestB", "", Said{}},
		"other words":            {"", "mongodb Redis redis2 everything", Said{}},
	} {
		assert.Equal(t, tc.want, Told([]Annotation{{Title: OthersTitle, Message: tc.others}, {Title: MissingTitle, Message: tc.missing}}), name)
	}
}

func TestShort(t *testing.T) {
	assert.Equal(t, strings.Repeat("ї", 5), short(strings.Repeat("ї", 5), 5))
	cut := short(strings.Repeat("ї", 6), 5)
	assert.Equal(t, "їїїї…", cut)
	assert.True(t, utf8.ValidString(short("a\xffb", 5)))
}
