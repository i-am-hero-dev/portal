package web

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	thoughtmodel "iamhero.dev/internal/thought/model"
)

// The address at the end of a note that iamhero wrote is a link. A captured text
// stays text: anybody can write one.
func TestInboxItem_LinkOfANotice(t *testing.T) {
	const url = "https://hub.example/projects/1/settings/orchestrator"
	item := &thoughtmodel.Thought{Content: "Stopped\nRaise the limit:\n" + url, Tags: []string{thoughtmodel.TagNotice}}
	html := func() string {
		var buf bytes.Buffer
		require.NoError(t, InboxItemRow(itemFor(item)).Render(t.Context(), &buf))
		return buf.String()
	}
	assert.Contains(t, html(), `href="`+url+`"`)
	assert.Contains(t, html(), ">Stopped</p>")
	assert.Contains(t, html(), ">Raise the limit</a>")
	item.Content = url
	assert.Contains(t, html(), ">"+url+"</a>", "nothing else names it")
	for _, text := range []string{"Task review\n- DEMO-1", "see javascript:alert(1)", ""} {
		item.Content = text
		assert.NotContains(t, html(), "<a ", text)
	}
	item.Content, item.Tags = "read "+url, nil
	assert.NotContains(t, html(), "<a ")
}
