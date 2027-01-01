package views

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// The button says what goes out; it is read from the data, not from the agent's text.
func TestQuestionsPanel_Publish(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID(), Questions: []model.Question{{
		ID: "Q0", Text: "Blue?", Recommended: "Yes", AskedBy: "Claude",
	}, {
		ID: "Q1", Text: "Ship it?", Recommended: "Yes", OwnerHands: "Permission", AskedBy: "Claude",
		Publish: &model.Publish{Repo: "acme/lib", Version: "v1.2.0", SHA: "a1b2c3d4e5f60718293a4b5c6d7e8f9001122334"},
	}}}
	out := renderSource(t, QuestionsPanel(NewQuestionsData(tk)))
	assert.Contains(t, out, ">PUBLISH v1.2.0</button>")
	assert.NotContains(t, out, "hx-confirm", "one press publishes")
	warning := strings.Index(out, "A published version cannot be deleted.")
	assert.Positive(t, warning)
	assert.Less(t, warning, strings.Index(out, ">PUBLISH v1.2.0</button>"), "it is read before the button")
	assert.Contains(t, out, `href="https://github.com/acme/lib/commit/a1b2c3d4e5f60718293a4b5c6d7e8f9001122334"`)
	assert.Equal(t, 1, strings.Count(out, "data-row-action="), "Enter on ACCEPT of another question does not move the focus to PUBLISH")
	assert.Contains(t, out, `data-row-action="publish-Q1"`)
	assert.NotContains(t, out, "ACCEPT records your yes, it hands nothing over", "here a yes does something")
}
