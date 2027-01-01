package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"github.com/stretchr/testify/mock"
	"iamhero.dev/internal/wal"
	walmocks "iamhero.dev/internal/wal/mocks"
	"iamhero.dev/internal/wal/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// walSeen records what reached the WAL service; entries are what a read answers.
type walSeen struct {
	appended []wal.AppendInput
	read     []wal.ReadInput
	entries  []model.Entry
}

func walMock(t *testing.T, f *walSeen) *walmocks.Service {
	m := walmocks.NewService(t)
	m.EXPECT().Append(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, in *wal.AppendInput) (*model.Entry, error) {
		f.appended = append(f.appended, *in)
		return &model.Entry{ID: bson.NewObjectID(), ProjectKey: in.ProjectKey, Kind: model.KindNote, Title: in.Title, CreatedAt: utc.Now()}, nil
	}).Maybe()
	m.EXPECT().Read(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, in *wal.ReadInput) ([]model.Entry, error) {
		f.read = append(f.read, *in)
		return f.entries, nil
	}).Maybe()
	return m
}

func walServer(t *testing.T, f *walSeen) *Server {
	return &Server{cfg: Config{WAL: walMock(t, f), Logger: zap.NewNop()}}
}

func TestWALAppend_SessionFromInputElseFromActor(t *testing.T) {
	f := &walSeen{}
	s := walServer(t, f)
	ctx := actor.Set(tenant.Set(context.Background(), "t1"), actor.Actor{ID: "tok#pid42", Type: actor.TypeAgent, Name: "planner"})
	_, out, err := s.walAppend(ctx, nil, WALAppendIn{ProjectKey: "HERO", Title: "t"})
	require.NoError(t, err)
	assert.NotEmpty(t, out.Entry.ID)
	assert.Equal(t, "pid42", f.appended[0].Session, "the token's session part")
	assert.Equal(t, "planner", f.appended[0].Author)

	_, _, err = s.walAppend(ctx, nil, WALAppendIn{ProjectKey: "HERO", Title: "t", SessionID: "mine"})
	require.NoError(t, err)
	assert.Equal(t, "mine", f.appended[1].Session)
}

func TestWALRead_SinceAndNextBefore(t *testing.T) {
	f := &walSeen{}
	for i := 0; i < 2; i++ {
		f.entries = append(f.entries, model.Entry{ID: bson.NewObjectID(), Kind: model.KindLive, Title: "x", CreatedAt: utc.Now()})
	}
	s := walServer(t, f)
	ctx := tenant.Set(context.Background(), "t1")

	_, out, err := s.walRead(ctx, nil, WALReadIn{ProjectKey: "hero", Limit: 2, Since: "2026-12-19T10:00:00Z"})
	require.NoError(t, err)
	assert.Equal(t, "HERO", out.ProjectKey)
	assert.Equal(t, time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC), f.read[0].Since)
	assert.Equal(t, f.entries[1].ID.Hex(), out.NextBefore, "a full page offers the next one")

	_, out, err = s.walRead(ctx, nil, WALReadIn{ProjectKey: "HERO", Limit: 5})
	require.NoError(t, err)
	assert.Empty(t, out.NextBefore, "a short page is the last")

	_, _, err = s.walRead(ctx, nil, WALReadIn{ProjectKey: "HERO", Since: "yesterday"})
	assert.Error(t, err)
}

// The Stop hook of the project calls wal_read with a plain JSON-RPC POST (no
// SDK, no initialize) and reads structuredContent. This pins that wire shape.
func TestWALRead_PlainJSONRPCPost(t *testing.T) {
	f := &walSeen{entries: []model.Entry{{ID: bson.NewObjectID(), Kind: model.KindNote, Title: "x", CreatedAt: utc.Now()}}}
	cfg := quietConfig(t)
	cfg.WAL = walMock(t, f)
	srv, err := New(cfg)
	require.NoError(t, err)

	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"wal_read","arguments":{"project_key":"HERO","session_id":"s1","since":"2026-12-19T10:00:00Z","limit":1}}}`
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body)).WithContext(tenant.Set(context.Background(), "t1"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	rec := httptest.NewRecorder()
	srv.handler.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var resp struct {
		Result struct {
			IsError           bool `json:"isError"`
			StructuredContent struct {
				Entries []struct {
					Title string `json:"title"`
				} `json:"entries"`
			} `json:"structuredContent"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp), rec.Body.String())
	assert.False(t, resp.Result.IsError)
	require.Len(t, resp.Result.StructuredContent.Entries, 1)
	assert.Equal(t, "x", resp.Result.StructuredContent.Entries[0].Title)
	assert.Equal(t, "s1", f.read[0].Session)
}

// The owner does not read the WAL: what waits for them is a question on the task.
func TestWALAppend_ALineForTheOwnerIsNoQuestion(t *testing.T) {
	s := walServer(t, &walSeen{})
	ctx := actor.Set(tenant.Set(context.Background(), "t1"), actor.Actor{ID: "tok#pid42", Type: actor.TypeAgent, Name: "planner"})
	for body, warned := range map[string]bool{
		"- done: x\n- owner: run make release":  true,
		"**Owner:** run make release":           true,
		"- decision: the owner said yes":        false,
		"- open: the review, the task owner: x": false,
	} {
		_, out, err := s.walAppend(ctx, nil, WALAppendIn{ProjectKey: "DEMO", Title: "t", Body: body})
		require.NoError(t, err)
		assert.NotEmpty(t, out.Entry.ID, "it is stored all the same")
		assert.Equal(t, warned, strings.Contains(out.Warning, "ask_owner"), body)
	}
}
