package handlers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/dockertool"
)

type deltaConflict struct{ recordSvc }

func (*deltaConflict) AcceptDelta(context.Context, []byte, bool, string, model.TranscriptCursor) (*agentevent.TranscriptResult, *model.TranscriptCursor, error) {
	return nil, &model.TranscriptCursor{}, nil
}

func TestTranscriptDeltaHandlerResponses(t *testing.T) {
	for _, tt := range []struct {
		name, from string
		service    agentevent.TranscriptWriter
		status     int
	}{
		{"unavailable", "120", &recordSvc{}, http.StatusNotFound},
		{"invalid-prefix", "bad", &deltaConflict{}, http.StatusUnprocessableEntity},
		{"reset", "120", &deltaConflict{}, http.StatusConflict},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, model.TranscriptDeltaPath, strings.NewReader(okBody))
			req.Header.Set("X-Test-Tenant", "u1")
			req.Header.Set(model.TranscriptIndexHeader, tt.from)
			req.Header.Set(model.TranscriptDigestHeader, strings.Repeat("a", 64))
			resp, err := transcriptApp(tt.service).Test(req, dockertool.RequestLimit)
			require.NoError(t, err)
			defer resp.Body.Close()
			require.Equal(t, tt.status, resp.StatusCode)
			if tt.status == http.StatusConflict {
				var cursor model.TranscriptCursor
				require.NoError(t, json.NewDecoder(resp.Body).Decode(&cursor))
				require.Zero(t, cursor)
			}
		})
	}
}
