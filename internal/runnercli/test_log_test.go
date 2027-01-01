package runnercli

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func write(t *testing.T, e *logEnd, parts ...string) {
	t.Helper()
	for _, p := range parts {
		n, err := e.Write([]byte(p))
		require.NoError(t, err)
		require.Equal(t, len(p), n)
	}
}

func TestLogEnd_KeepsTheEnd(t *testing.T) {
	t.Parallel()
	e := newLogEnd(10)
	for range 100 {
		write(t, e, "0123456789abc\n")
	}
	assert.Equal(t, "456789abc\n", e.String())
	assert.LessOrEqual(t, len(e.buf), 2*e.limit+14)
}

// A value that the cut parts from its name is masked: the name was there when the line
// was read.
func TestLogEnd_MasksBeforeTheCut(t *testing.T) {
	t.Parallel()
	const secret = "correct-horse-battery-staple"
	for limit := 5; limit < 80; limit++ {
		e := newLogEnd(limit)
		write(t, e, "before\npassword=", secret+"\nafter it\n")
		for n := 6; n <= len(secret); n++ {
			require.NotContains(t, e.String(), secret[len(secret)-n:], limit)
		}
	}
}

// A heartbeat between two writes does not show half a credential.
func TestLogEnd_ShowsNoUnfinishedLine(t *testing.T) {
	t.Parallel()
	e := newLogEnd(1000)
	write(t, e, "ok\ntok", "en=abc")
	assert.Equal(t, "ok\n", e.String())
	write(t, e, "defghij")
	assert.Equal(t, "ok\n", e.String())
	write(t, e, "\n-----BEGIN PRIVATE KEY-----\nMIIabc\n")
	assert.Equal(t, "ok\ntoken=***\n*** (private key)\n*** (private key)\n", e.String())
	write(t, e, "-----END PRIVATE KEY-----\nlast password: hunter2hunter2")
	e.finish()
	assert.True(t, strings.HasSuffix(e.String(), "\nlast password: ***"), e.String())
}

func TestLogEnd_LeavesAnEndlessLineOut(t *testing.T) {
	t.Parallel()
	e := newLogEnd(1000)
	write(t, e, "password="+strings.Repeat("x", maxTestLine), "yyy\nnext\n")
	assert.Equal(t, "(a line of more than 64 KB is left out)\nnext\n", e.String())
	assert.LessOrEqual(t, cap(e.line), 2*maxTestLine)
}

// A key that begins in a line that is left out is a key all the same, also when its mark
// comes in two parts.
func TestLogEnd_FindsAKeyInAnEndlessLine(t *testing.T) {
	t.Parallel()
	const body = "MIIEvQIBADANBgkqhkiG9w0BAQEFAASC"
	for cut := 1; cut < len("-----BEGIN PRIVATE KEY-----"); cut++ {
		e := newLogEnd(10_000)
		begin := "-----BEGIN PRIVATE KEY-----"
		write(t, e, strings.Repeat(".", maxTestLine+1), strings.Repeat(".", 1000)+begin[:cut], begin[cut:], strings.Repeat(" ", 1000), "\n"+body+"\n")
		require.NotContains(t, e.String(), body, cut) // a heartbeat
		write(t, e, body+"\n-----END PRIVATE KEY-----\nafter\n")
		require.NotContains(t, e.String(), body, cut)
		require.True(t, strings.HasSuffix(e.String(), "\nafter\n"), cut)
	}
	e := newLogEnd(10_000) // and one that ends there
	write(t, e, "-----BEGIN PRIVATE KEY-----\n", strings.Repeat("x", maxTestLine), "-----END PRI", "VATE KEY-----\nafter\n")
	assert.True(t, strings.HasSuffix(e.String(), "\nafter\n"), e.String())
}

// The label of the mark may be longer than what is kept of the line.
func TestLogEnd_FindsAKeyWithALongLabel(t *testing.T) {
	t.Parallel()
	const body = "MIIEvQIBADANBgkqhkiG9w0BAQEFAASC"
	for _, size := range []int{0, 1, 260, 5000, maxTestLine + 10} {
		label := strings.Repeat("A", size) + " PRIVATE KEY-----"
		for _, step := range []int{1, 7, 100, 1 << 20} {
			e := newLogEnd(10_000)
			write(t, e, strings.Repeat(".", maxTestLine+1))
			inParts(t, e, "-----BEGIN "+label, step)
			write(t, e, "\n"+body+"\n")
			require.NotContains(t, e.String(), body, "%d %d", size, step) // a heartbeat
			write(t, e, strings.Repeat(".", maxTestLine+1))
			inParts(t, e, "-----END "+label, step)
			write(t, e, "\nafter\n")
			require.NotContains(t, e.String(), body, "%d %d", size, step)
			require.True(t, strings.HasSuffix(e.String(), "\nafter\n"), "%d %d", size, step)
		}
	}
}

func inParts(t *testing.T, e *logEnd, text string, size int) {
	t.Helper()
	for len(text) > 0 {
		n := min(size, len(text))
		write(t, e, text[:n])
		text = text[n:]
	}
}
