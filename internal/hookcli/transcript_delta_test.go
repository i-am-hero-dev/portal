package hookcli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
)

func TestTranscriptDeltaSendsSuffixAndRecoversFromOldCursor(t *testing.T) {
	turns := make([]model.TurnInput, 3001)
	for i := range turns {
		turns[i] = model.TurnInput{Role: model.RoleUser, Text: fmt.Sprintf("turn %d", i), At: time.Unix(int64(i), 0).UTC().Format(time.RFC3339)}
	}
	type request struct {
		path        string
		from, count int
	}
	var fromServer model.TranscriptCursor
	var reset bool
	var requests []request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		body, err := model.Inflate(raw, true)
		require.NoError(t, err)
		var in model.TranscriptInput
		require.NoError(t, json.Unmarshal(body, &in))
		from, _ := strconv.Atoi(r.Header.Get(model.TranscriptIndexHeader))
		requests = append(requests, request{r.URL.Path, from, len(in.Turns)})
		if r.URL.Path == model.TranscriptDeltaPath && (reset || fromServer.Digest != "" && from != fromServer.Count) {
			w.WriteHeader(http.StatusConflict)
			require.NoError(t, json.NewEncoder(w).Encode(fromServer))
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	cfg := testCfg(t, server.URL)
	base, err := (model.TranscriptCursor{}).Extend(turns[:3000])
	require.NoError(t, err)
	body, err := json.Marshal(model.TranscriptInput{SessionID: "s1", Turns: turns})
	require.NoError(t, err)
	receipt, err := sendTranscriptBody(context.Background(), cfg, body, base)
	require.NoError(t, err)
	require.Equal(t, &base, receipt.PendingBase)
	require.Equal(t, []request{{model.TranscriptDeltaPath, 3000, 1}}, requests)

	fromServer, err = (model.TranscriptCursor{}).Extend(turns[:50])
	require.NoError(t, err)
	requests = nil
	_, err = sendTranscriptBody(context.Background(), cfg, body, base)
	require.NoError(t, err)
	require.Equal(t, []request{{model.TranscriptDeltaPath, 3000, 1}, {model.TranscriptDeltaPath, 50, 2951}}, requests)

	fromServer, err = (model.TranscriptCursor{}).Extend(turns)
	require.NoError(t, err)
	requests = nil
	_, err = sendTranscriptBody(context.Background(), cfg, body, base)
	require.NoError(t, err)
	require.Equal(t, []request{{model.TranscriptDeltaPath, 3000, 1}}, requests)

	reset = true
	fromServer = model.TranscriptCursor{}
	requests = nil
	recovered, err := sendTranscriptBody(context.Background(), cfg, body, *receipt.PendingBase)
	require.NoError(t, err)
	require.Nil(t, recovered.PendingBase)
	require.Equal(t, []request{{model.TranscriptDeltaPath, 3000, 1}, {transcriptURLPath, 0, 3001}}, requests)

	requests = nil
	turns[17].Text = "new late subagent entry"
	body, err = json.Marshal(model.TranscriptInput{SessionID: "s1", Turns: turns})
	require.NoError(t, err)
	_, err = sendTranscriptBody(context.Background(), cfg, body, base)
	require.NoError(t, err)
	require.Equal(t, []request{{transcriptURLPath, 0, 3001}}, requests)
}
