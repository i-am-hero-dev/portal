package views

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
)

func TestCodexApproval_CommandAndFolderFirst(t *testing.T) {
	input := `{"availableDecisions":["accept","cancel"],"command":"/bin/zsh -lc date","commandActions":[{"type":"unknown"}],"cwd":"/work/acme","environmentId":"local","itemId":"call_1","kind":"command","networkApprovalContext":null,"reason":"Need the date","startedAtMs":1,"threadId":"th","turnId":"tu"}`
	card := service.ApprovalCard{SessionApproval: model.SessionApproval{Handle: "aa", Tool: "Bash"}, Description: "Need the date", Input: input, Complete: true}
	render := func(d *ApprovalsData) string {
		var b bytes.Buffer
		require.NoError(t, SessionApprovals(*d, false).Render(t.Context(), &b))
		return b.String()
	}
	out := render(&ApprovalsData{Codex: true, Cards: []service.ApprovalCard{card}})
	fold := strings.Index(out, "<details id=\"approval-aa-more\"")
	require.Positive(t, fold)
	require.Less(t, strings.Index(out, "/bin/zsh -lc date"), strings.Index(out, "/work/acme"))
	require.Less(t, strings.Index(out, "/work/acme"), fold)
	require.Contains(t, out, "+10 more fields")
	require.Greater(t, strings.Index(out, "availableDecisions"), fold)
	require.Greater(t, strings.Index(out, `id="allow-aa"`), fold)

	// A field that widens what is allowed is never folded.
	card.Input = `{"grantRoot":"/","itemId":"call_1","networkApprovalContext":{"host":"example.com"},"kind":"stdin"}`
	shown, folded := (&ApprovalsData{Codex: true}).input(&card)
	require.Len(t, folded, 1)
	require.Len(t, shown, 3)

	card.Input = `{"command":"ls","turnId":"mine"}`
	_, folded = (&ApprovalsData{}).input(&card)
	require.Empty(t, folded, "in a Claude request every field is an argument")
}

func TestCodexSession_GoalNoteIsNoError(t *testing.T) {
	raw, err := json.Marshal(agent.Event{Kind: agent.EventGoal, Err: "unsupported"})
	require.NoError(t, err)
	d := StoredSession(&model.Run{ID: bson.NewObjectID()}, []model.SessionEvent{{Seq: 1, Payload: string(raw)}}, agent.Capabilities{}, false)
	require.False(t, d.Events[0].Failed)
	require.Contains(t, d.Events[0].Text, "Codex got its task at the start")
}

func TestSessionLine_LongAnswerIsWhole(t *testing.T) {
	l := sessionLine{Agent: true, Markdown: true, Text: strings.Repeat("a long answer ", 1000) + "the end"}
	l.fold()
	require.Empty(t, l.Cut)
	require.True(t, strings.HasSuffix(l.Text, "the end"))
	l = sessionLine{Agent: true, Markdown: true, Text: strings.Repeat("a", 20001)}
	l.fold()
	require.Contains(t, l.Cut, "20,000")
}
