package sessionchannel

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentmsg"
)

func TestFitReply(t *testing.T) {
	require.Equal(t, agentmsg.MaxDirectText, maxReply, "the hub's limit")
	fits := strings.Repeat("ї", maxReply)
	assert.Equal(t, fits, FitReply(fits), "characters, not bytes")
	assert.Equal(t, fits, FitReply(fits+"\n\n"), "the hub trims too")

	got := FitReply("Start " + strings.Repeat("ї", 5994))
	assert.Equal(t, maxReply, utf8.RuneCountInString(got))
	assert.True(t, utf8.ValidString(got))
	assert.True(t, strings.HasPrefix(got, "Start ї"))
	assert.True(t, strings.HasSuffix(got, "[iamhero cut this answer: it has 6000 characters, a message holds 4000. Ask the session for the rest.]"), got[len(got)-150:])
	assert.Equal(t, got, FitReply(got), "cut once")
}

// An answer longer than the old limit of a line (64 KB) comes through, cut.
func TestReplyListener_LongAnswerIsRead(t *testing.T) {
	stored := make(chan string, 1)
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		stored <- in["text"]
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(hub.Close)
	dir, err := os.MkdirTemp("/tmp", "ihl")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	peer, ready := filepath.Join(dir, "1.sock"), make(chan struct{})
	l := &ReplyListener{
		Path: listenPath(peer), Peer: peer, Ready: ready,
		Logf: func(string, ...any) {}, // it may log after the end of the test, when the post is cut off
		Post: postReply(hub.Client(), hub.URL, "t", func() string { return "s1" }),
	}
	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { done <- l.Run(ctx) }()
	<-ready
	c, err := net.Dial("unix", l.Path)
	require.NoError(t, err)
	_, err = c.Write(frameFrom(t, "uds:"+peer, strings.Repeat("ї", 100_000)))
	require.NoError(t, err)
	require.NoError(t, c.Close())
	select {
	case got := <-stored:
		assert.Equal(t, maxReply, utf8.RuneCountInString(got))
		assert.Contains(t, got, "it has 100000 characters")
	case <-time.After(5 * time.Second):
		t.Error("the answer was lost")
	}
	cancel()
	require.NoError(t, <-done)
}
