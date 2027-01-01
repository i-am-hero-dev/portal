package assistant_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/assistant"
	"iamhero.dev/internal/assistant/mocks"
	"iamhero.dev/internal/assistant/protocol"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/tenant"
)

// onlyHost fails and counts every request that leaves for another host.
type onlyHost struct {
	next    http.RoundTripper
	host    string
	outside atomic.Int32
}

func (o *onlyHost) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != o.host {
		o.outside.Add(1)
		return nil, errors.New("no outside call is allowed in a turn: " + r.URL.Host)
	}
	return o.next.RoundTrip(r)
}

// conversation is a mock of the store that keeps the messages of one conversation.
type conversation struct {
	*mocks.Conversations
	mu   sync.Mutex
	kept []assistant.Message
}

func newConversation(t *testing.T, tenantID string, id bson.ObjectID) *conversation {
	t.Helper()
	c := &conversation{Conversations: mocks.NewConversations(t)}
	mine := mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == tenantID })
	c.EXPECT().SpentToday(mine).Return(0, nil).Times(3)
	c.EXPECT().Session(mine, id).Return("").Times(3)
	c.EXPECT().Add(mine, mock.Anything).RunAndReturn(func(_ context.Context, m *assistant.Message) error {
		c.mu.Lock()
		defer c.mu.Unlock()
		assert.Equal(t, id, m.TaskID)
		c.kept = append(c.kept, *m)
		return nil
	})
	return c
}

func (c *conversation) messages() []assistant.Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.kept
}

// A turn runs with the stored text and calls nobody but the
// assistant runner; so do two turns at once. Without a stored text the turn
// says so and keeps nothing.
func TestGoalsTurn_UsesTheStoredSkillOnly(t *testing.T) {
	ctx := tenant.Set(context.Background(), "t1")
	project := bson.NewObjectID()
	kept := newConversation(t, "t1", project)
	projects, tokens, skill := mocks.NewProjectGetter(t), mocks.NewTokens(t), mocks.NewSkillSource(t)
	projects.EXPECT().GetByID(mock.Anything, project.Hex()).Return(&projectmodel.Project{ID: project, Key: "ACME", Name: "Comics"}, nil)
	token := &tokenmodel.Token{ID: bson.NewObjectID()}
	tokens.EXPECT().Create(mock.Anything, mock.Anything).Return(token, "tok", nil).Times(3)
	tokens.EXPECT().Revoke(mock.Anything, token.ID.Hex()).Return(nil).Times(3)

	var turns, withSkill atomic.Int32
	runner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req protocol.RunRequest
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		turns.Add(1)
		if strings.Contains(req.SystemPrompt, "stored interview rules") {
			withSkill.Add(1)
		}
		assert.NoError(t, json.NewEncoder(w).Encode(protocol.Event{Type: protocol.EventDone}))
	}))
	defer runner.Close()
	guard := &onlyHost{next: http.DefaultTransport, host: strings.TrimPrefix(runner.URL, "http://")}
	http.DefaultTransport = guard
	defer func() { http.DefaultTransport = guard.next }()

	s := assistant.NewService(assistant.Config{DayUSD: 1}, kept, assistant.NewRunner(runner.URL, "s"), nil, tokens, zap.NewNop()).WithGoals(projects, skill)
	turn := func() error { return s.GoalsTurn(ctx, project.Hex(), "hi", func(*assistant.Message) {}) }

	skill.EXPECT().SkillText(mock.Anything).Return("", assistant.ErrSkillNotLoaded).Once()
	require.ErrorIs(t, turn(), assistant.ErrSkillNotLoaded)
	require.Empty(t, kept.messages())
	require.Zero(t, turns.Load())

	skill.EXPECT().SkillText(mock.Anything).Return("stored interview rules", nil).Times(3)
	require.NoError(t, turn())
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { assert.NoError(t, turn()) })
	}
	wg.Wait()
	assert.EqualValues(t, 3, turns.Load())
	assert.EqualValues(t, 3, withSkill.Load())
	assert.Zero(t, guard.outside.Load())
	roles := map[string]int{}
	for _, m := range kept.messages() {
		roles[m.Role]++
	}
	assert.Equal(t, map[string]int{assistant.RoleUser: 3, assistant.RoleAssistant: 3}, roles, "each turn keeps its message and the answer")
}
