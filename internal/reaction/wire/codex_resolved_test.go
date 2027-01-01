package wire

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/reaction/wire/mocks"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/tasktier"
)

func TestQuoted_APatchIsWholeOrNamedTooLong(t *testing.T) {
	const text = "please review"
	patch := "-a\n+ї"
	room := agentmsg.MaxDirectText - utf8.RuneCountInString(quoted(mergeNote, text, proto.ResolutionPatch, patch))
	fill := patch + strings.Repeat("ї", room)

	full := quoted(mergeNote, text, proto.ResolutionPatch, fill)
	assert.Equal(t, agentmsg.MaxDirectText, utf8.RuneCountInString(full))
	assert.Contains(t, full, fill+patchBelow)
	over := quoted(mergeNote, text, proto.ResolutionPatch, fill+"ї")
	assert.Equal(t, mergeNote+"\n\n"+patchTooLong+"\n\n"+text, over)

	for outcome, said := range map[string]string{
		proto.ResolutionNone: patchNone, proto.ResolutionTooLong: patchTooLong, proto.ResolutionUnavailable: patchUnavailable, "": patchUnavailable,
	} {
		assert.Equal(t, mergeNote+"\n\n"+said+"\n\n"+text, quoted(mergeNote, text, outcome, ""), outcome)
	}
	long := strings.Repeat("x", agentmsg.MaxDirectText-utf8.RuneCountInString(mergeNote)-2)
	assert.Equal(t, mergeNote+"\n\n"+long, quoted(mergeNote, long, proto.ResolutionNone, ""), "no room for a reason")
}

func TestHostedFirst_TheRequestQuotesTheResolution(t *testing.T) {
	f, kept, resolved := &hostedFake{}, mocks.NewRequests(t), mocks.NewResolutions(t)
	h := &HostedFirst{Hosted: f, Tasks: f, Open: f, Note: noteOf(mergeNote, nil), Requests: kept, Resolved: resolved}
	a := &reaction.Attempt{RunID: bson.NewObjectID(), Session: "codex-open", KeepsRequest: true}
	r := &reaction.Record{Review: tasktier.ReviewCodex, OwnerID: "alice", Repo: "acme/shop", SHA: "abc"}
	want := quoted(mergeNote, "please review", proto.ResolutionPatch, "-a\n+b")
	resolved.EXPECT().Of(mock.Anything, mock.Anything, "alice", "acme/shop", "abc").Return(proto.ResolutionPatch, "-a\n+b").Once()
	kept.EXPECT().KeepRequest(mock.Anything, mock.Anything, a.RunID, want).Return(want, nil).Once()

	_, err := h.Ask(t.Context(), r, a, "please review")

	require.NoError(t, err)
	assert.Equal(t, want, f.text)
}
