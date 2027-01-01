package codexrollout

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	gptA = "gpt-a"
	gptB = "gpt-b"
)

// at is a time n seconds into the thread.
func at(n int) string { return fmt.Sprintf("2026-12-01T10:00:%02d.000Z", n) }

func use(in, cached, out int) string {
	return fmt.Sprintf(`{"input_tokens":%d,"cached_input_tokens":%d,"cache_write_input_tokens":0,"output_tokens":%d,"reasoning_output_tokens":1,"total_tokens":%d}`, in, cached, out, in+out)
}

func record(n int, id, model string, in, cached, out int) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"token_usage_record","payload":{"response_id":%q,"model":%q,"usage":%s,"thread_token_usage":%s}}`,
		at(n), id, model, use(in, cached, out), use(9999, 0, 9999))
}

func count(n int, total, last string) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":%s,"last_token_usage":%s}}}`, at(n), total, last)
}

func turn(n int, model string) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"turn_context","payload":{"model":%q}}`, at(n), model)
}

func compacted(n int) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"compacted","payload":{"message":"private text"}}`, at(n))
}

func nullCount(n int) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":null}}`, at(n))
}

func head(thread, session string) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":%q,"session_id":%q}}`, at(0), thread, session)
}

// write appends lines to the thread's rollout.
func write(t *testing.T, dir, thread string, lines ...string) string {
	t.Helper()
	path := filepath.Join(dir, "2026", "12", "01", "rollout-2026-12-01T10-00-00-"+thread+".jsonl")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	fd, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	for _, l := range lines {
		_, err = fd.WriteString(l + "\n")
		require.NoError(t, err)
	}
	require.NoError(t, fd.Close())
	return path
}

func TestRead_CountsEachRequestOnce(t *testing.T) {
	for name, tt := range map[string]struct {
		lines []string
		want  []Entry
	}{
		"several requests in one turn, a repeated response id, events ignored": {
			[]string{
				turn(1, gptA), record(2, "r1", gptA, 100, 60, 10), count(2, use(100, 60, 10), use(100, 60, 10)),
				record(3, "r2", gptA, 200, 100, 20), record(3, "r2", gptA, 200, 100, 20), record(4, "r3", gptA, 300, 200, 30),
			},
			[]Entry{
				{At: at(2), Model: gptA, In: 40, CacheRead: 60, Out: 10},
				{At: at(3), Model: gptA, In: 100, CacheRead: 100, Out: 20},
				{At: at(4), Model: gptA, In: 100, CacheRead: 200, Out: 30},
			},
		},
		"the model changes inside the thread": {
			[]string{turn(1, gptA), record(2, "r1", gptA, 10, 0, 1), turn(3, gptB), record(4, "r2", gptB, 20, 0, 2)},
			[]Entry{{At: at(2), Model: gptA, In: 10, Out: 1}, {At: at(4), Model: gptB, In: 20, Out: 2}},
		},
		"a reviewer thread that starts with another thread's total": {
			[]string{compacted(1), count(1, use(5000, 0, 50), use(900, 0, 0)), record(2, "r1", gptA, 30, 0, 3), count(2, use(5030, 0, 53), use(30, 0, 3))},
			[]Entry{{At: at(2), Model: gptA, In: 30, Out: 3}},
		},
		"no records: what the total grew by": {
			[]string{
				turn(1, gptA), nullCount(1),
				count(2, use(100, 60, 10), use(100, 60, 10)), count(3, use(100, 60, 10), use(100, 60, 10)),
				nullCount(3), turn(3, gptB), count(4, use(150, 80, 15), use(50, 20, 5)),
				compacted(5), count(5, use(150, 80, 15), use(77, 0, 0)), count(6, use(160, 80, 16), use(10, 0, 1)),
			},
			[]Entry{
				{At: at(2), Model: gptA, In: 40, CacheRead: 60, Out: 10},
				{At: at(4), Model: gptB, In: 30, CacheRead: 20, Out: 5},
				{At: at(6), Model: gptB, In: 10, Out: 1},
			},
		},
		"no records: the total starts over": {
			[]string{turn(1, gptA), count(2, use(100, 0, 10), use(100, 0, 10)), count(3, use(20, 0, 2), use(20, 0, 2)), count(4, use(50, 0, 5), use(30, 0, 3))},
			[]Entry{{At: at(2), Model: gptA, In: 100, Out: 10}, {At: at(3), Model: gptA, In: 20, Out: 2}, {At: at(4), Model: gptA, In: 30, Out: 3}},
		},
		"no records: it starts with another thread's total": {
			[]string{turn(1, gptA), compacted(1), count(1, use(5000, 0, 50), use(900, 0, 0)), count(2, use(5030, 0, 53), use(30, 0, 3))},
			[]Entry{{At: at(2), Model: gptA, In: 30, Out: 3}},
		},
		"no request at all":            {[]string{turn(1, gptA), nullCount(2)}, nil},
		"a message that quotes a mark": {[]string{`{"type":"response_item","payload":{"text":"\"token_usage_record\""}}`, `{"token_count"`}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, "t1", append([]string{head("t1", "t1")}, tt.lines...)...)
			r := Reader{Files: Files{Dir: dir}}
			for range 2 { // reading again changes nothing
				got, err := r.Read([]string{"t1"})
				require.NoError(t, err)
				assert.Equal(t, tt.want, got["t1"])
			}
		})
	}
}

func TestRead_SubagentsCountForTheirSession(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "root", head("root", "root"), record(1, "a", gptA, 10, 0, 1), record(5, "b", gptA, 10, 0, 2))
	write(t, dir, "child", head("child", "root"), record(3, "c", gptB, 10, 0, 3))
	write(t, dir, "other", head("other", "other"), record(2, "d", gptA, 10, 0, 9))
	r := Reader{Files: Files{Dir: dir}}
	got, err := r.Read([]string{"root", "unknown"})
	require.NoError(t, err)
	assert.Equal(t, map[string][]Entry{"root": {
		{At: at(1), Model: gptA, In: 10, Out: 1},
		{At: at(3), Model: gptB, In: 10, Out: 3, Sidechain: true},
		{At: at(5), Model: gptA, In: 10, Out: 2},
	}}, got)
}

// The same request in several files of a session counts once, for the
// session's own thread when that has it, also when the copy shows up later.
// Another session's request with the same id is its own.
func TestRead_ARequestInSeveralFilesCountsOnce(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "a-child", head("a-child", "root"), record(1, "same", gptA, 10, 0, 1), record(2, "own-1", gptB, 10, 0, 2))
	write(t, dir, "b-child", head("b-child", "root"), record(2, "own-1", gptB, 10, 0, 2), record(3, "own-2", gptB, 10, 0, 3))
	write(t, dir, "root", head("root", "root"), record(1, "same", gptA, 10, 0, 1))
	write(t, dir, "other", head("other", "other"), record(1, "same", gptA, 10, 0, 1))
	want := []Entry{
		{At: at(1), Model: gptA, In: 10, Out: 1},
		{At: at(2), Model: gptB, In: 10, Out: 2, Sidechain: true},
		{At: at(3), Model: gptB, In: 10, Out: 3, Sidechain: true},
	}
	r := Reader{Files: Files{Dir: dir}}
	for range 2 {
		got, err := r.Read([]string{"root", "other"})
		require.NoError(t, err)
		assert.Equal(t, want, got["root"])
		assert.Len(t, got["other"], 1)
		write(t, dir, "b-child", record(4, "same", gptA, 10, 0, 1)) // a late copy
	}
}

// A growing file is read on from where the last read stopped, a half-written
// line waits, a file written anew is read from its start.
func TestRead_FollowsAGrowingFile(t *testing.T) {
	dir := t.TempDir()
	r := Reader{Files: Files{Dir: dir}}
	n := func() int {
		got, err := r.Read([]string{"t1"})
		require.NoError(t, err)
		return len(got["t1"])
	}
	assert.Zero(t, n(), "no file yet")
	path := write(t, dir, "t1", head("t1", "t1"), record(1, "a", gptA, 10, 0, 1))
	assert.Equal(t, 1, n())

	fd, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	half := record(2, "b", gptA, 10, 0, 1)
	_, err = fd.WriteString(half[:40])
	require.NoError(t, err)
	assert.Equal(t, 1, n())
	_, err = fd.WriteString(half[40:] + "\n")
	require.NoError(t, err)
	require.NoError(t, fd.Close())
	assert.Equal(t, 2, n())

	require.NoError(t, os.WriteFile(path, []byte(head("t1", "t1")+"\n"), 0o600))
	assert.Zero(t, n())
}

func TestRead_NoCodexOnThisMachine(t *testing.T) {
	r := Reader{Files: Files{Dir: filepath.Join(t.TempDir(), "none")}}
	got, err := r.Read([]string{"t1"})
	require.NoError(t, err)
	assert.Empty(t, got)
}
