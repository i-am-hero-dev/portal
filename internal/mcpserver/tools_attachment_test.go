package mcpserver

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/errx"
)

// Exactly one of task_key and project_key is required; the check runs
// before any lookup, so no services are needed.
func TestAttachmentUploadURL_NeedsExactlyOneKey(t *testing.T) {
	srv := &Server{}
	for _, in := range []UploadURLIn{{}, {TaskKey: "HERO-1", ProjectKey: "HERO"}} {
		_, _, err := srv.attachmentUploadURL(context.Background(), nil, in)
		require.Error(t, err)
		assert.Equal(t, 422, errx.HTTPStatus(err), "%+v", in)
	}
}

// Only one way to upload is offered: agents given upload_url beside
// prepare_url kept posting the file to the hub.
func TestUploadResponse_OffersOneWay(t *testing.T) {
	exp := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	const u = "https://hub.example/uploads/tok"

	raw, err := json.Marshal(uploadResponse(u, exp, "<file>", true))
	require.NoError(t, err)
	assert.JSONEq(t, `{"expires_at":"2026-05-01T10:00:00Z",
		"upload_url":"",
		"how":"POST JSON {name,size} to prepare_url; PUT the raw bytes to the put_url it returns (curl --fail -X PUT --data-binary @<file> <put_url>, no iamhero credentials); POST complete_url without a body; GET status_url until state is ready or failed.",
		"prepare_url":"`+u+`/prepare","complete_url":"`+u+`/complete","status_url":"`+u+`/status"}`, string(raw))

	hub := uploadResponse(u, exp, "<file>", false)
	assert.Equal(t, UploadURLOut{UploadURL: u, ExpiresAt: "2026-05-01T10:00:00Z", How: "curl -F file=@<file> " + u}, hub)
}
