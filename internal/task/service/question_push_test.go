package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// An open scenarios page follows every answer that moves the revision of the scenarios.
func TestPublishAnswered_RefreshesTheScenarios(t *testing.T) {
	at := utc.Now()
	for name, c := range map[string]struct {
		q    model.Question
		want bool
	}{
		"the owner":              {model.Question{ID: "Q2", AnsweredAt: &at, AnsweredWith: model.AnswerChat, Answer: "Red"}, true},
		"two models":             {model.Question{ID: "Q2", AnsweredAt: &at, AnsweredWith: model.AnswerAgreed}, false},
		"two models, in place":   {model.Question{ID: "Q2", Replaces: "Q1", AnsweredAt: &at, AnsweredWith: model.AnswerAgreed}, true},
		"asked, not yet decided": {model.Question{ID: "Q2", Replaces: "Q1"}, false},
	} {
		svc, pub := newTestService(t, &mockStorage{}, &mockProjectStorage{})
		tk := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Questions: []model.Question{{ID: "Q1", AnsweredAt: &at}}}
		moved := tk.WithDecisions([]model.Question{c.q}, "", "", at) != nil
		require.Equal(t, c.want, moved, name)
		svc.publishAnswered(testCtx(), tk, []model.Question{c.q})
		require.Len(t, pub.published, 1, name)
		require.Equal(t, moved, strings.Contains(strings.Join(pub.published[0].Meta.TaskPanels, " "), "scenarios"), name)
	}
}
