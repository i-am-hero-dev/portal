package codexrollout

import (
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func event(n int, kind string) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":%q,"last_agent_message":"text"}}`, at(n), kind)
}

func TestThread_TellsWhenTheTurnIsOver(t *testing.T) {
	dir := t.TempDir()
	path := write(t, dir, "a", head("a", "a"), event(1, "task_started"), record(2, "r1", "m", 10, 4, 1))
	write(t, dir, "sub", head("sub", "a"), event(1, "task_started"), record(3, "r2", "m", 5, 0, 1))
	r := Reader{Files: Files{Dir: dir}}
	add := func(line string) Thread {
		t.Helper()
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		require.NoError(t, err)
		_, err = f.WriteString(line)
		require.NoError(t, err)
		require.NoError(t, f.Close())
		got, err := r.Thread("a")
		require.NoError(t, err)
		return got
	}
	got := add("")
	require.Len(t, got.Requests, 2, "its subagent's request too")
	require.False(t, got.Over)

	got = add(record(5, "r3", "m", 7, 0, 1) + "\n" + event(6, "task_complete") + "\n")
	require.Len(t, got.Requests, 3)
	require.False(t, got.Over, "its subagent still works")
	require.True(t, got.Ended, "its own turn is over")
	require.Equal(t, "text", got.Answer)
	write(t, dir, "sub", event(6, "task_complete"))
	got = add("")
	require.True(t, got.Over)
	require.False(t, got.Aborted)

	require.False(t, add(event(7, "task_started")+"\n").Over, "the next turn runs")
	got = add(event(8, "turn_aborted") + "\n")
	require.True(t, got.Over)
	require.True(t, got.Aborted)
	require.True(t, got.Ended)
	require.Empty(t, got.Answer, "not that of the turn before")

	got, err := r.Thread("nobody")
	require.NoError(t, err)
	require.Equal(t, Thread{}, got)
}

func TestThread_TellsWhenTheLoginIsUsedUp(t *testing.T) {
	limits := func(n int, primary, secondary float64) string {
		return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":null,"rate_limits":{"primary":{"used_percent":%g,"resets_at":1777903200},"secondary":{"used_percent":%g,"resets_at":1778903200}}}}`, at(n), primary, secondary)
	}
	for _, c := range []struct {
		lines []string
		want  int64
	}{
		{[]string{limits(2, 40, 90)}, 0},
		{[]string{limits(2, 100, 90)}, 1777903200},
		{[]string{limits(2, 100, 100)}, 1778903200},
		{[]string{limits(2, 100, 90), limits(3, 1, 90)}, 0},
	} {
		dir := t.TempDir()
		write(t, dir, "a", append([]string{head("a", "a"), event(1, "task_started")}, c.lines...)...)
		r := Reader{Files: Files{Dir: dir}}
		got, err := r.Thread("a")
		require.NoError(t, err)
		require.Equal(t, 1, got.Turns)
		if c.want == 0 {
			require.Zero(t, got.UsedUpUntil)
		} else {
			require.Equal(t, c.want, got.UsedUpUntil.Unix())
		}
	}
}
