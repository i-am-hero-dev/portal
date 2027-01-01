package runnercli

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runnercli/mocks"
)

type posted struct {
	text    string
	replace bool
}

// fakeSender is what a LogSender mock keeps: the posts; err (if set) is returned for each.
type fakeSender struct {
	mu    sync.Mutex
	posts []posted
	err   error
}

func (f *fakeSender) mock(t *testing.T) *mocks.LogSender {
	t.Helper()
	m := mocks.NewLogSender(t)
	m.EXPECT().SendLog(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(f.send).Maybe()
	return m
}

func (f *fakeSender) send(_ context.Context, _, text string, replace bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.posts = append(f.posts, posted{text, replace})
	return nil
}

func (f *fakeSender) all() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var b strings.Builder
	for _, p := range f.posts {
		b.WriteString(p.text)
	}
	return b.String()
}

func newShipper(t *testing.T, f *fakeSender, values ...string) *LogShipper {
	t.Helper()
	return &LogShipper{Send: f.mock(t), RunID: runA, Mask: NewMasker(values...), Log: zap.NewNop()}
}

func TestLogShipper_SendsWholeLinesMaskedAndFlushesTheRestAtTheEnd(t *testing.T) {
	f := &fakeSender{}
	s := newShipper(t, f, "run-secret-value")
	s.Write("first line with run-secret-value\nsecond is not fin")
	s.flush(context.Background(), false)
	require.Equal(t, "first line with ***\n", f.all(), "only complete lines go; the secret is masked")

	s.Write("ished\n")
	s.flush(context.Background(), false)
	require.Equal(t, "first line with ***\nsecond is not finished\n", f.all(), "the half line is whole now")

	s.Write("no newline at the end ghp_abcdefghijklmnopqrstuvwxyz0123")
	s.flush(context.Background(), false)
	require.NotContains(t, f.all(), "no newline", "a partial line waits")
	s.flush(context.Background(), true)
	require.True(t, strings.HasSuffix(f.all(), "no newline at the end ***"), "the final flush sends it, masked")
}

func TestLogShipper_ASecretSplitByTheFlushBoundaryIsStillMasked(t *testing.T) {
	f := &fakeSender{}
	s := newShipper(t, f, "abcdef-secret-ghijkl")
	s.Write("token is abcdef-sec")
	s.flush(context.Background(), false) // nothing: no newline yet
	s.Write("ret-ghijkl\n")
	s.flush(context.Background(), false)
	require.Equal(t, "token is ***\n", f.all())
}

func TestLogShipper_BigOutputIsSplitUnderTheHubCap(t *testing.T) {
	t.Parallel()
	f := &fakeSender{}
	s := newShipper(t, f)
	line := strings.Repeat("é", 1000) + "\n" // 2 bytes per character
	s.Write(strings.Repeat(line, 80))        // ~160 KB
	s.flush(context.Background(), true)
	require.Greater(t, len(f.posts), 1)
	for _, p := range f.posts {
		require.LessOrEqual(t, len(p.text), proto.MaxLogChunk)
		require.True(t, strings.HasSuffix(p.text, "\n"), "cut at a line end")
	}
	require.Len(t, f.all(), len(strings.Repeat(line, 80)))

	// One endless line is cut inside the cap too, never inside a character.
	f2 := &fakeSender{}
	s2 := newShipper(t, f2)
	s2.Write(strings.Repeat("é", 40000)) // 80 KB, no newline
	s2.flush(context.Background(), true)
	for _, p := range f2.posts {
		require.LessOrEqual(t, len(p.text), proto.MaxLogChunk)
		require.NotContains(t, p.text, "�", "no half characters")
	}
}

func TestLogShipper_SnapshotReplacesAndIsSentOnlyWhenItChanged(t *testing.T) {
	f := &fakeSender{}
	s := newShipper(t, f, "run-secret-value")
	s.Snapshot("screen run-secret-value one")
	s.flush(context.Background(), false)
	s.Snapshot("screen run-secret-value one")
	s.flush(context.Background(), false)
	s.Snapshot("screen two")
	s.flush(context.Background(), false)
	require.Equal(t, []posted{{"screen *** one", true}, {"screen two", true}}, f.posts)
}

func TestLogShipper_ErrorsDropTheChunk_AndAGoneRunStopsShipping(t *testing.T) {
	f := &fakeSender{err: errors.New("hub is away")}
	s := newShipper(t, f)
	s.Write("lost\n")
	s.flush(context.Background(), false)
	f.mu.Lock()
	f.err = nil
	f.mu.Unlock()
	s.Write("kept\n")
	s.flush(context.Background(), false)
	require.Equal(t, "kept\n", f.all(), "a failed chunk is dropped, not repeated")

	f.mu.Lock()
	f.err = ErrRunGone
	f.mu.Unlock()
	s.Write("x\n")
	s.flush(context.Background(), false)
	f.mu.Lock()
	f.err = nil
	f.mu.Unlock()
	s.Write("after\n")
	s.flush(context.Background(), false)
	require.Equal(t, "kept\n", f.all(), "the hub ended the run: nothing more is sent")
}

func TestLogShipper_StartShipsInTheBackgroundAndStopFlushes(t *testing.T) {
	f := &fakeSender{}
	s := newShipper(t, f)
	s.Every = 5 * time.Millisecond
	stop := s.Start(context.Background())
	s.Write("live line\n")
	eventually(t, func() bool { return f.all() == "live line\n" }, 15*time.Second, 5*time.Millisecond)
	s.Write("tail without newline")
	stop()
	stop() // twice is fine
	require.Equal(t, "live line\ntail without newline", f.all())
}
