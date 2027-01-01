package runnercli

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
)

func TestDirectUpload_RunnerSendsBytesOnlyToObjectOrigin(t *testing.T) {
	var put atomic.Int32
	obj := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil || r.Method != http.MethodPut || r.Header.Get("Authorization") != "" || string(b) != "result" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		put.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer obj.Close()

	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case proto.PathHello:
			_, _ = io.WriteString(w, `{"direct_uploads":true}`)
		case "/api/runner/v1/runs/run/files/prepare":
			if r.Header.Get("Authorization") != "Bearer runner-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, `{"put_url":"`+obj.URL+`/stage","complete_url":"/uploads/capability/complete","status_url":"/uploads/capability/status"}`)
		case "/uploads/capability/complete":
			_, _ = io.WriteString(w, `{"state":"ready"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer hub.Close()
	c := NewClient(hub.URL, "runner-token")
	c.http = obj.Client()
	_, err := c.Hello(context.Background(), &proto.Hello{})
	require.NoError(t, err)
	require.NoError(t, c.AttachFile(context.Background(), "run", "result.txt", []byte("result")))
	require.EqualValues(t, 1, put.Load())
}
