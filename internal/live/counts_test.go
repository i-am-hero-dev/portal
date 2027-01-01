package live

import (
	"bufio"
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// readCounts opens the stream, runs publish, waits, closes the hub and returns what the stream wrote.
func readCounts(t *testing.T, app *fiber.App, hub *Hub, publish func(), wait time.Duration) string {
	t.Helper()
	return readStream(t, "/events/stream", app, hub, publish, wait)
}

func readStream(t *testing.T, url string, app *fiber.App, hub *Hub, publish func(), wait time.Duration) string {
	t.Helper()
	go func() {
		for i := 0; i < 200; i++ {
			hub.mu.Lock()
			n := len(hub.subs["t1"])
			hub.mu.Unlock()
			if n > 0 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		publish()
		time.Sleep(wait)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = hub.Close(ctx)
	}()
	resp, err := app.Test(httptest.NewRequest("GET", url, nil), fiber.TestConfig{Timeout: 30 * time.Second})
	require.NoError(t, err)
	var sb strings.Builder
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		sb.WriteString(sc.Text() + "\n")
	}
	return sb.String()
}

// awaited keeps what a stream writes and says when the wanted text is in it.
type awaited struct {
	strings.Builder
	want string
	seen chan struct{}
}

func (a *awaited) Write(p []byte) (int, error) {
	had := strings.Contains(a.String(), a.want)
	n, err := a.Builder.Write(p)
	if !had && strings.Contains(a.String(), a.want) {
		close(a.seen)
	}
	return n, err
}

// readUntil reads a stream until want is in it, however slow the machine is, and
// for the time after longer. Without want it gives up and returns what came.
func readUntil(t *testing.T, h *Handler, want string, after time.Duration) string {
	t.Helper()
	sub, err := h.hub.SubscribeAs("t1", "t1")
	require.NoError(t, err)
	out, done := &awaited{want: want, seen: make(chan struct{})}, make(chan struct{})
	go func() {
		defer close(done)
		defer sub.Close()
		h.pump(tenant.Set(context.Background(), "t1"), bufio.NewWriter(out), sub, func(Message) bool { return true }, pageTime(""))
	}()
	select {
	case <-out.seen:
		time.Sleep(after)
	case <-time.After(20 * time.Second):
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	require.NoError(t, h.hub.Close(ctx))
	<-done
	return out.String()
}

// A page gets the numbers when its stream opens, and once more for a burst of
// changes (not one per change): no sidebar request is needed.
func TestStream_PushesCountsOnOpenAndOncePerBurst(t *testing.T) {
	hub := NewHub(0, 0, nil)
	var calls atomic.Int32
	h := NewHandler(hub, nil).WithCounts(func(context.Context) (Counts, error) {
		calls.Add(1)
		return Counts{Data: `{"inbox":3}`, Next: utc.Now().Add(time.Hour)}, nil
	})
	out := readCounts(t, streamApp(h), hub, func() {
		time.Sleep(50 * time.Millisecond) // the open push is done
		for i := 0; i < 5; i++ {
			hub.Publish("t1", Message{Event: EventGTDChanged})
		}
	}, 600*time.Millisecond)
	assert.Equal(t, 2, strings.Count(out, "event: counts\n"), out)
	assert.Contains(t, out, `data: {"inbox":3}`)
	assert.EqualValues(t, 2, calls.Load())
}

// A due date passing changes a count with no write: the stream recounts at the
// boundary the counts function names.
func TestStream_RecountsAtTheBoundary(t *testing.T) {
	hub := NewHub(0, 0, nil)
	var calls atomic.Int32
	h := NewHandler(hub, nil).WithCounts(func(context.Context) (Counts, error) {
		n := calls.Add(1)
		if n == 1 {
			return Counts{Data: `{"overdue":0}`, Next: utc.Now().Add(100 * time.Millisecond)}, nil // a due time 100 ms away
		}
		return Counts{Data: `{"overdue":1}`, Next: utc.Now().Add(time.Hour)}, nil
	})
	out := readUntil(t, h, `{"overdue":1}`, 0)
	assert.Contains(t, out, `{"overdue":0}`)
	assert.Contains(t, out, `{"overdue":1}`, out)
}

// Every event name the task, project and thought services publish must be a
// topic the stream listens to, or a write path leaves the sidebar counts
// stale. New names fail here until they are added to Topics.
func TestEveryPublishedEventIsATopic(t *testing.T) {
	re := regexp.MustCompile(`publishEvent\(\s*ctx,\s*"([a-z.]+)"`)
	seen := map[string]bool{}
	for _, dir := range []string{"task/service", "project/service", "thought/service"} {
		files, err := filepath.Glob(filepath.Join("..", dir, "*.go"))
		require.NoError(t, err)
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			b, err := os.ReadFile(f)
			require.NoError(t, err)
			for _, m := range re.FindAllStringSubmatch(string(b), -1) {
				seen[m[1]] = true
			}
		}
	}
	require.NotEmpty(t, seen, "the scan found no publishEvent calls; did the call shape change?")
	for name := range seen {
		assert.Truef(t, known(name), "event %q is published but is not in live.Topics", name)
	}
}

// A job outside the thought service that inserts into the inbox collection
// must announce thought.created in its own package, or the inbox count stays
// stale until a reload. The scan finds those inserts and the announcement.
func TestEveryInboxInsertIsAnnounced(t *testing.T) {
	insert := regexp.MustCompile(`(?i)\bthoughts\.InsertOne\(`)
	found := 0
	err := filepath.WalkDir(filepath.Join("..", ".."), func(path string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() && d.Name() == ".claude" {
			return filepath.SkipDir // other checkouts of this repository live there
		}
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		b, rerr := os.ReadFile(path) //nolint:gosec // a test reading the repository's own sources
		if rerr != nil || !insert.Match(b) || strings.Contains(path, "internal/thought/storage") {
			return rerr
		}
		found++
		pkg, gerr := filepath.Glob(filepath.Join(filepath.Dir(path), "*.go"))
		require.NoError(t, gerr)
		announced := false
		for _, f := range pkg {
			src, _ := os.ReadFile(f)
			if !strings.HasSuffix(f, "_test.go") && strings.Contains(string(src), `"thought.created"`) {
				announced = true
			}
		}
		assert.Truef(t, announced, "%s inserts into the inbox but its package never publishes thought.created", path)
		return nil
	})
	require.NoError(t, err)
	require.NotZero(t, found, "the scan found no inbox inserts; did the call shape change?")
}

// Streams that share a tenant, area scope, focus and person share one
// recount: two tabs and one change cost one computation, and both tabs get
// the result.
func TestStream_SameSessionStreamsShareOneRecount(t *testing.T) {
	hub := NewHub(0, 0, nil)
	var calls atomic.Int32
	h := NewHandler(hub, nil).WithCounts(func(context.Context) (Counts, error) {
		return Counts{Data: `{"n":` + strconv.Itoa(int(calls.Add(1))) + `}`, Next: utc.Now().Add(time.Hour)}, nil
	})
	app := streamApp(h)
	read := func() <-chan string {
		ch := make(chan string, 1)
		go func() {
			resp, err := app.Test(httptest.NewRequest("GET", "/events/stream", nil), fiber.TestConfig{Timeout: 30 * time.Second})
			if err != nil {
				ch <- err.Error()
				return
			}
			var sb strings.Builder
			sc := bufio.NewScanner(resp.Body)
			for sc.Scan() {
				sb.WriteString(sc.Text() + "\n")
			}
			ch <- sb.String()
		}()
		return ch
	}
	a, b := read(), read()
	for i := 0; i < 200; i++ {
		hub.mu.Lock()
		n := len(hub.subs["t1"])
		hub.mu.Unlock()
		if n == 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(500 * time.Millisecond) // the open result reached both
	opened := calls.Load()
	hub.Publish("t1", Message{Event: EventGTDChanged})
	time.Sleep(700 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	require.NoError(t, hub.Close(ctx))
	outA, outB := <-a, <-b

	assert.EqualValues(t, 1, opened, "the open of two streams is one computation")
	assert.EqualValues(t, 2, calls.Load(), "one change is one more computation")
	for _, out := range []string{outA, outB} {
		assert.Equal(t, 2, strings.Count(out, "event: counts\n"), out)
		assert.Contains(t, out, `data: {"n":2}`)
	}
}
