package web

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
)

func TestFilteredQuestions_Markdown(t *testing.T) {
	var out bytes.Buffer
	require.NoError(t, FilteredQuestions([]filteredQuestion{{TaskID: "a", Key: "DEMO-2", Q: model.Question{
		ID: "Q1", Text: "See [the page](/sessions) <script>x</script>", Recommended: "- DEMO-1", Triage: &model.QuestionTriage{Reason: "a <b>rule</b>"},
	}}}).Render(t.Context(), &out))
	assert.Contains(t, out.String(), `<a href="/sessions" target="_blank" rel="noopener noreferrer">the page</a>`)
	assert.Contains(t, out.String(), `<li><a href="/t/DEMO-1"`)
	assert.NotContains(t, out.String(), "<script")
	assert.Contains(t, out.String(), "a &lt;b&gt;rule")
}
