package views

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/markdown"
	"iamhero.dev/pkg/utc"
)

const commandPayload = "<img src=x onerror=alert(1)> <script>alert(1)</script> [x](javascript:alert(1))"

func renderCommentList(t *testing.T, items []CommentItem) string {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, CommentList(items, "t1").Render(context.Background(), &buf))
	return buf.String()
}

// A command is a comment of its own type: it carries the chip and the
// provenance class, and its text, written by the owner or pasted from
// anywhere, never comes out as live markup.
func TestCommentList_CommandIsDistinctAndEscaped(t *testing.T) {
	c := &model.Comment{Type: model.CommentCommand, Body: commandPayload, AuthorType: "user", CreatedAt: utc.Now()}
	item := FromCommentModel(c, Reader{})
	html, err := markdown.RenderToHTML(item.Body)
	require.NoError(t, err)
	item.BodyHTML = string(html)

	out := renderCommentList(t, []CommentItem{item})
	assert.Contains(t, out, `t-chip t-c-yellow`)
	assert.Contains(t, out, ">command<")
	assert.Contains(t, out, "t-cmd-body")
	for _, live := range []string{"<img src=x", "<script>alert", `href="javascript:`} {
		assert.NotContains(t, out, live)
	}

	// Without rendered HTML the body falls back to templ-escaped text.
	item.BodyHTML = ""
	out = renderCommentList(t, []CommentItem{item})
	assert.Contains(t, out, "&lt;img src=x onerror=alert(1)&gt;")
	assert.NotContains(t, out, "<img src=x")
}

func TestCommentList_NoteHasNoCommandStyling(t *testing.T) {
	out := renderCommentList(t, []CommentItem{{ID: "c1", TaskID: "t1", Author: "you", Type: "note", Body: "hi", CreatedAt: utc.Now()}})
	assert.NotContains(t, out, "t-cmd-body")
	assert.NotContains(t, out, ">command<")
}

func TestCommentForm_HasCommentAndCommandButtons(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, CommentTab(nil, "t1").Render(context.Background(), &buf))
	out := buf.String()
	assert.Contains(t, out, `value="command">Command</button>`)
	assert.Contains(t, out, `value="comment">Comment</button>`)
	assert.Equal(t, 2, strings.Count(out, `name="kind"`))
	assert.Contains(t, out, `data-dialog-open="help-comment-form"`)
	assert.Contains(t, out, `id="help-comment-form"`)
}
