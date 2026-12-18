package model_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/admin/model"
	authmodel "iamhero.dev/internal/auth/model"
)

// A list row says where the account came from in one short line: the
// referrer is cut to its host, the full address stays on the user page.
func TestSourceOf(t *testing.T) {
	assert.Empty(t, model.SourceOf(nil))
	assert.Empty(t, model.SourceOf(&authmodel.Signup{Provider: "github"}), "direct visit with no tags")
	assert.Equal(t, "UA · news.example.com · x", model.SourceOf(&authmodel.Signup{
		Country: "UA", Referrer: "https://news.example.com/a/very/long/path?x=1", UTMSource: "x",
	}))
	assert.Equal(t, "news.example.com:8080", model.SourceOf(&authmodel.Signup{Referrer: "http://news.example.com:8080/a"}))
	assert.Equal(t, "just text", model.SourceOf(&authmodel.Signup{Referrer: " just text "}), "not an address: kept as text")
	got := model.SourceOf(&authmodel.Signup{Referrer: strings.Repeat("a", 200)})
	assert.Len(t, []rune(got), 61, "text is cut so a row stays short")
	assert.Equal(t, "javascript:alert(1)", model.SourceOf(&authmodel.Signup{Referrer: "javascript:alert(1)"}), "shown as text, never a link")
}
