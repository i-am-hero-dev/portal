package hookcli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const gotMessage = `{"type":"user","message":{"content":"DEMO-1 is yours (hero-msg:` + idA + `)"}}`

// flightHub answers work_in_flight with one task as change makes it.
func flightHub(t *testing.T, change func(task, assignment map[string]any)) (cfg Config, calls *int) {
	t.Helper()
	calls = new(int)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		*calls++
		a := map[string]any{"session_id": "sess-1", "message_id": idA}
		k := map[string]any{"task_key": "DEMO-1", "status": "todo", "assignment": a}
		if change != nil {
			change(k, a)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"structuredContent": map[string]any{"tasks": []any{k}}}})
	}))
	t.Cleanup(srv.Close)
	return testCfg(t, srv.URL), calls
}

func TestCheckTaken_ATaskWithoutAClaimOrAQuestion(t *testing.T) {
	cfg, _ := flightHub(t, nil)
	out := checkTaken(context.Background(), cfg, walStop(t, nil, gotMessage))
	require.NotNil(t, out)
	assert.Equal(t, "block", out.Decision)
	for _, want := range []string{"DEMO-1", "claim_task", `"session_id":"sess-1"`, "ask_owner", "unassign_task"} {
		assert.Contains(t, out.Reason, want)
	}
	assert.Nil(t, checkTaken(context.Background(), cfg, walStop(t, nil, gotMessage)), "said once, also at the end of a later turn")
}

// The step to settle a text has no claim, so the hook does not ask for one.
func TestCheckTaken_OnlyTheText(t *testing.T) {
	cfg, _ := flightHub(t, func(_, a map[string]any) { a["step"] = "settle_text" })
	out := checkTaken(context.Background(), cfg, walStop(t, nil, gotMessage))
	require.NotNil(t, out)
	assert.Equal(t, "block", out.Decision)
	assert.Contains(t, out.Reason, "settle the text of DEMO-1")
	assert.Contains(t, out.Reason, "do not claim the task")
	assert.NotContains(t, out.Reason, "claim_task it")
}

func TestCheckTaken_LetsItStop(t *testing.T) {
	for name, change := range map[string]func(task, a map[string]any){
		"claimed":         func(k, _ map[string]any) { k["claimed_by"] = "bob" },
		"asked":           func(k, _ map[string]any) { k["open_questions"] = 1 },
		"on hold":         func(k, _ map[string]any) { k["status"] = "hold" },
		"handed over":     func(k, _ map[string]any) { k["status"] = "review" },
		"ran out":         func(_, a map[string]any) { a["expired"] = true },
		"another session": func(_, a map[string]any) { a["session_id"] = "sess-10" },
		"it is its next":  func(_, a map[string]any) { a["session_busy"] = true },
		"not read yet":    func(_, a map[string]any) { a["message_id"] = idB },
		"only a review":   func(k, _ map[string]any) { delete(k, "assignment") },
	} {
		t.Run(name, func(t *testing.T) {
			cfg, calls := flightHub(t, change)
			assert.Nil(t, checkTaken(context.Background(), cfg, walStop(t, nil, gotMessage)))
			assert.Equal(t, 1, *calls)
		})
	}
}

func TestCheckTaken_DoesNotAskTheHub(t *testing.T) {
	cfg, calls := flightHub(t, nil)
	assert.Nil(t, checkTaken(context.Background(), cfg, walStop(t, map[string]any{"stop_hook_active": true}, gotMessage)), "never blocks twice")
	assert.Nil(t, checkTaken(context.Background(), cfg, walStop(t, map[string]any{"hook_event_name": "SubagentStop"}, gotMessage)))
	assert.Nil(t, checkTaken(context.Background(), cfg, walStop(t, nil, walChat)), "no message of iamhero")
	assert.Zero(t, *calls)
}

// The hook notes what the session got: after a long turn the message is far back.
func TestCheckTaken_AMessageFarBack(t *testing.T) {
	cfg, _ := flightHub(t, nil)
	tr := filepath.Join(t.TempDir(), "t.jsonl")
	writeLines(t, tr, gotMessage)
	payload, err := json.Marshal(map[string]any{"hook_event_name": "Stop", "session_id": "sess-1", "transcript_path": tr})
	require.NoError(t, err)
	SendSeen(context.Background(), cfg, payload)
	writeLines(t, tr, gotMessage, `{"type":"user","message":{"content":"`+strings.Repeat("x", seenFirstTail+10)+`"}}`, walChat)
	ids, _, ok := scanSeen(tr, -1)
	require.True(t, ok)
	require.Empty(t, ids, "the end of the transcript does not have it")

	require.NotNil(t, checkTaken(context.Background(), cfg, payload))
	assert.Nil(t, checkTaken(context.Background(), cfg, payload), "said once")
}

func TestCheckTaken_LaterItIsFree(t *testing.T) {
	for name, wait := range map[string]func(task, a map[string]any){
		"busy":    func(_, a map[string]any) { a["session_busy"] = true },
		"on hold": func(k, _ map[string]any) { k["status"] = "hold" },
		"asked":   func(k, _ map[string]any) { k["open_questions"] = 1 },
	} {
		t.Run(name, func(t *testing.T) {
			waits := true
			cfg, _ := flightHub(t, func(k, a map[string]any) {
				if waits {
					wait(k, a)
				}
			})
			require.Nil(t, checkTaken(context.Background(), cfg, walStop(t, nil, gotMessage)))
			waits = false
			assert.NotNil(t, checkTaken(context.Background(), cfg, walStop(t, nil, gotMessage)))
		})
	}
}

func TestCheckTaken_TheMessageIsNotConfirmedYet(t *testing.T) {
	confirmed := false
	cfg, _ := flightHub(t, func(_, a map[string]any) {
		if !confirmed {
			a["message_id"] = ""
		}
	})
	require.Nil(t, checkTaken(context.Background(), cfg, walStop(t, nil, gotMessage)))
	confirmed = true
	assert.NotNil(t, checkTaken(context.Background(), cfg, walStop(t, nil, gotMessage)))
}

// An answer as long as the limit may leave the task out: nothing is settled by it.
func TestCheckTaken_TheAnswerIsCut(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		_ = json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"structuredContent": map[string]any{"tasks": make([]struct{}, flightLimit)}}})
	}))
	t.Cleanup(srv.Close)
	cfg := testCfg(t, srv.URL)
	for range 2 {
		assert.Nil(t, checkTaken(context.Background(), cfg, walStop(t, nil, gotMessage)))
	}
	assert.Equal(t, 2, calls)
}

func TestCheckTaken_ASettledOneIsNotAskedAgain(t *testing.T) {
	cfg, calls := flightHub(t, func(k, _ map[string]any) { delete(k, "assignment") })
	for range 2 {
		assert.Nil(t, checkTaken(context.Background(), cfg, walStop(t, nil, gotMessage)))
	}
	assert.Equal(t, 1, *calls)
}

func TestCheckTaken_AnOutagePasses(t *testing.T) {
	cfg, _ := walHub(t, 500, 0)
	assert.Nil(t, checkTaken(context.Background(), cfg, walStop(t, nil, gotMessage)))
}

func TestBoth(t *testing.T) {
	block, warn := &walOutput{Decision: "block", Reason: "claim it"}, &walOutput{SystemMessage: "skipped"}
	assert.Nil(t, both(nil, nil))
	assert.Equal(t, block, both(block, nil))
	assert.Equal(t, block, both(nil, block))
	assert.Equal(t, &walOutput{Decision: "block", Reason: "claim it", SystemMessage: "skipped"}, both(warn, block))
	assert.Equal(t, "claim it\n\nclaim it", both(block, block).Reason)
}
