package model

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const fileSHA = "0123456789abcdef0123456789abcdef01234567"

func TestParseRepoFile(t *testing.T) {
	f, err := ParseRepoFile("https://github.com/Acme/app/blob/" + strings.ToUpper(fileSHA) + "/docs/a%20b/gantt.svg?plain=1#L10")
	require.NoError(t, err)
	assert.Equal(t, RepoFile{Repo: "Acme/app", SHA: fileSHA, Path: "docs/a b/gantt.svg"}, f)
	assert.Equal(t, "acme/app@"+fileSHA+":docs/a b/gantt.svg", f.Key())
	assert.Equal(t, "https://github.com/Acme/app/blob/"+fileSHA+"/docs/a%20b/gantt.svg", f.URL())

	short, err := ParseRepoFile("https://github.com/acme/app/blob/0123456/a.md")
	require.NoError(t, err)
	assert.Equal(t, "0123456", short.SHA)

	for _, ref := range []string{"main", "v1.2.3", "feature/x", "HEAD", "012345", fileSHA + "0"} {
		_, err := ParseRepoFile("https://github.com/acme/app/blob/" + ref + "/docs/a.md")
		assert.ErrorIs(t, err, ErrFileNeedsSHA, ref)
	}
	for _, bad := range []string{
		"https://example.com/acme/app/blob/" + fileSHA + "/a.md",
		"https://github.com/acme/app/pull/3",
		"https://github.com/acme/app/blob/" + fileSHA,
		"https://github.com/acme/../blob/" + fileSHA + "/a.md",
		"https://github.com/acme/app/blob/" + fileSHA + "/docs/%2e%2e/a.md",
		"https://github.com/acme/app/blob/" + fileSHA + "/docs%2Fa.md",
		"https://github.com/acme/app/blob/" + fileSHA + "/docs/%0aa.md",
		"https://github.com/acme/app/blob/" + fileSHA + "/" + strings.Repeat("a", 501),
		"javascript:alert(1)",
	} {
		_, err := ParseRepoFile(bad)
		assert.Error(t, err, bad)
	}
}

func TestSettleFileLinks(t *testing.T) {
	at, main := "https://github.com/acme/app/blob/"+fileSHA+"/a.svg", "https://github.com/acme/app/blob/main/a.svg"
	settle := func(old []Link, l Link) (string, error) {
		links := []Link{l}
		err := SettleFileLinks(old, links)
		return links[0].Kind, err
	}
	kind, err := settle(nil, Link{Kind: LinkOther, URL: at})
	require.NoError(t, err)
	assert.Equal(t, LinkFile, kind, "a pasted address becomes a file")
	kind, err = settle(nil, Link{Kind: LinkDoc, URL: main})
	require.NoError(t, err)
	assert.Equal(t, LinkDoc, kind, "a kind of its own is kept")

	for _, k := range []string{LinkFile, LinkOther} {
		_, err = settle(nil, Link{Kind: k, URL: main})
		require.ErrorContains(t, err, "commit SHA is needed", k)
	}
	_, err = settle(nil, Link{Kind: LinkFile, URL: "https://example.com/a.svg"})
	require.Error(t, err)

	kind, err = settle([]Link{{Kind: LinkOther, URL: main}}, Link{Kind: LinkOther, URL: main})
	require.NoError(t, err, "an older link does not block the next edit of the list")
	assert.Equal(t, LinkOther, kind)
}

func TestFileKeys(t *testing.T) {
	at := "https://github.com/acme/app/blob/" + fileSHA + "/a.md"
	keys := FileKeys([]Link{{Kind: LinkFile, URL: at + "#L1"}, {Kind: LinkFile, URL: at + "#L9"}, {Kind: LinkDoc, URL: at}})
	assert.Equal(t, []string{"acme/app@" + fileSHA + ":a.md"}, keys)
}
