package runnercli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// strictHub refuses what the real hub refuses and confirms the rest.
func strictHub(t *testing.T) (p *KeeperPublisher, stored func() []agent.Event) {
	t.Helper()
	var got []agent.Event
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		if len(body) > proto.MaxSessionBatchBytes {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		var b proto.SessionBatch
		assert.NoError(t, json.Unmarshal(body, &b))
		got = append(got, b.Events...)
		assert.NoError(t, json.NewEncoder(w).Encode(proto.SessionAck{Confirmed: b.LastSeq}))
	}))
	t.Cleanup(srv.Close)
	p = &KeeperPublisher{hub: NewClient(srv.URL, "paired"), run: "0123456789abcdef01234567", epoch: 7}
	return p, func() []agent.Event { return got }
}

func TestKeeperPublisher_LargeEventDoesNotEndTheSession(t *testing.T) {
	p, stored := strictHub(t)
	// Under the limit as text, over it once JSON has escaped the brackets.
	text := strings.Repeat("<", proto.MaxSessionBatchBytes/4)
	raw, err := json.Marshal(map[string]string{"result": text})
	require.NoError(t, err)
	large := agent.Event{Seq: 1, Kind: agent.EventToolResult, Raw: raw, Tool: &agent.ToolCall{ID: "call-1", Name: "get_task", Output: text}}
	require.NoError(t, p.Publish(context.Background(), &large))
	require.NoError(t, p.Publish(context.Background(), &agent.Event{Seq: 2, Kind: agent.EventText, Text: "next"}))

	got := stored()
	require.Len(t, got, 2)
	require.Equal(t, &agent.ToolCall{ID: "call-1", Name: "get_task"}, got[0].Tool)
	require.Equal(t, "next", got[1].Text)
	require.Equal(t, text, large.Tool.Output, "the session's own event is not changed")
}

// The numbers of a Codex turn travel beside the event and count as well.
func TestKeeperPublisher_LargeAnswerWithUsageFits(t *testing.T) {
	p, stored := strictHub(t)
	p.usage = func(context.Context) (codexTurn, error) {
		return codexTurn{models: []model.StepModel{{Model: "gpt-6.2-sol", In: 5, USD: 0.5}}, usd: 0.5, main: "gpt-6.2-sol"}, nil
	}
	e := agent.Event{Seq: 1, Kind: agent.EventTurnEnd, Turn: &agent.TurnResult{CostUSD: 0.5, Model: "gpt-6.2-sol"}}
	bare, err := json.Marshal(&proto.SessionBatch{Events: []agent.Event{e}, LastSeq: 1})
	require.NoError(t, err)
	e.Turn.Text = strings.Repeat("x", proto.MaxSessionBatchBytes-len(bare)-len(`,"text":""`))
	require.NoError(t, p.Publish(t.Context(), &e))
	require.InDelta(t, 0.5, stored()[0].Turn.CostUSD, 1e-9)
}

func TestFitEvent_KeepsWhatTheHubCounts(t *testing.T) {
	big := strings.Repeat("x", proto.MaxSessionBatchBytes)
	input, err := json.Marshal(map[string]string{"command": big})
	require.NoError(t, err)
	src := &agent.Source{Keeper: "k", Seq: 4, Part: 1}
	for name, e := range map[string]agent.Event{
		"turn":     {Turn: &agent.TurnResult{CostUSD: 0.5, Model: "m", OutputTokens: 9, IsError: true, Text: big}},
		"approval": {Approval: &agent.Approval{ID: "req", Tool: "Bash", Outcome: "deny", Input: input}},
		"task":     {Task: &agent.Task{ID: "t", Status: agent.TaskRunning, Summary: big}},
		"text":     {Text: big, Steer: true, Goal: &agent.GoalApplied{Version: 3}},
		"error":    {Err: big, Resumed: true},
	} {
		t.Run(name, func(t *testing.T) {
			e.Seq, e.Kind, e.Source = 5, agent.EventOther, src
			out, fitErr := fitEvent(proto.SessionBatch{LastSeq: e.Seq}, &e)
			require.NoError(t, fitErr)
			sent, sentErr := json.Marshal(out)
			require.NoError(t, sentErr)
			require.Less(t, len(sent), proto.MaxSessionBatchBytes)
			require.Greater(t, len(sent), proto.MaxSessionEventBytes, "the hub marks it as cut only over its own limit")
			require.NotContains(t, string(sent), "xxxx")

			want := e
			want.Text, want.Err, want.Raw = "", "", out.Raw
			if e.Turn != nil {
				want.Turn = &agent.TurnResult{CostUSD: 0.5, Model: "m", OutputTokens: 9, IsError: true}
			}
			if e.Approval != nil {
				want.Approval = &agent.Approval{ID: "req", Tool: "Bash", Outcome: "deny"}
			}
			if e.Task != nil {
				want.Task = &agent.Task{ID: "t", Status: agent.TaskRunning}
			}
			require.Equal(t, &want, out)
		})
	}
	small := agent.Event{Seq: 1, Text: "hello"}
	out, err := fitEvent(proto.SessionBatch{LastSeq: small.Seq}, &small)
	require.NoError(t, err)
	require.Same(t, &small, out)
}

// fillStrings puts text into every string of an event, also of fields added to
// the library later.
func fillStrings(v reflect.Value, text string) {
	switch v.Kind() {
	case reflect.String:
		v.SetString(text)
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fillStrings(v.Elem(), text)
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				fillStrings(v.Field(i), text)
			}
		}
	case reflect.Slice:
		if v.Type() == reflect.TypeFor[json.RawMessage]() {
			raw, _ := json.Marshal(text)
			v.SetBytes(raw)
		}
	}
}

// Every name and id is over the limit on its own. The hub still takes the
// event, and confirms the next one.
func TestKeeperPublisher_HugeNamesAndIDsDoNotEndTheSession(t *testing.T) {
	huge := strings.Repeat("<", proto.MaxSessionBatchBytes+1) // 6 bytes each in JSON
	everything := agent.Event{}
	fillStrings(reflect.ValueOf(&everything).Elem(), huge)
	for name, e := range map[string]agent.Event{
		"tool name":  {Kind: agent.EventToolUse, Tool: &agent.ToolCall{ID: "call-1", Name: huge}},
		"tool id":    {Kind: agent.EventToolUse, Tool: &agent.ToolCall{ID: huge, Name: "Bash"}},
		"everything": everything,
	} {
		t.Run(name, func(t *testing.T) {
			p, stored := strictHub(t)
			p.commit = func(context.Context, string, int64) error { return nil }
			e.Seq = 1
			if e.Source != nil {
				e.Source.Seq = 1
			}
			require.NoError(t, p.Publish(context.Background(), &e))
			require.NoError(t, p.Publish(context.Background(), &agent.Event{Seq: 2, Kind: agent.EventText, Text: "next"}))
			require.EqualValues(t, 2, p.confirmed)
			got := stored()
			require.Len(t, got, 2)
			require.Greater(t, len(got[0].Raw), proto.MaxSessionEventBytes, "the hub marks it as cut")
			require.NotNil(t, got[0].Tool, "the details are kept, only shortened")
			require.NotEmpty(t, got[0].Tool.ID)
			require.NotEmpty(t, got[0].Tool.Name)
			require.Equal(t, "next", got[1].Text)
		})
	}

	bare := bareEvent(&everything)
	raw, err := json.Marshal(bare)
	require.NoError(t, err)
	require.Less(t, len(raw), proto.MaxSessionBatchBytes-2*proto.MaxSessionEventBytes, "the last resort fits with its filler")
}

func TestFitID(t *testing.T) {
	long := strings.Repeat("a", maxKeptField+1)
	require.Equal(t, "call-1", fitID("call-1"))
	require.Equal(t, fitID(long), fitID(long))
	require.NotEqual(t, fitID(long), fitID(long+"b"), "two long ids are not mixed up")
	require.LessOrEqual(t, len(fitID(long)), maxKeptField)
}
