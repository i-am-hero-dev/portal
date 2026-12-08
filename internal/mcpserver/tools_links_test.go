package mcpserver

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/task/model"
)

func TestLinkConversion_RoundTrip(t *testing.T) {
	in := []LinkIO{{Kind: "pr", Title: "Fix", URL: "https://github.com/a/b/pull/1", Note: "n"}}
	links := toModelLinks(in)
	assert.Equal(t, []model.Link{{Kind: "pr", Title: "Fix", URL: "https://github.com/a/b/pull/1", Note: "n"}}, links)
	assert.Equal(t, in, fromModelLinks(links))
	assert.Nil(t, fromModelLinks(nil), "no links are omitted from get_task")
	assert.NotNil(t, toModelLinks(nil), "an empty list stays non-nil so update_task can clear")
}
