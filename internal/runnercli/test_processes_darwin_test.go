package runnercli

import (
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestArgsAndEnv(t *testing.T) {
	t.Parallel()
	raw := func(count uint32, text string) []byte {
		return append(binary.NativeEndian.AppendUint32(nil, count), text...)
	}
	args, env := argsAndEnv(raw(2, "/bin/x\x00\x00\x00x\x00two\nlines\x00A=1\nB=2\x00C=3\x00"))
	assert.Equal(t, []string{"x", "two\nlines"}, args)
	assert.Equal(t, []string{"A=1\nB=2", "C=3"}, env)
	args, env = argsAndEnv(raw(9, "/bin/x\x00x\x00"))
	assert.Equal(t, []string{"x"}, args, "fewer than it says")
	assert.Empty(t, env)
	args, env = argsAndEnv([]byte{1})
	assert.Empty(t, args)
	assert.Empty(t, env)
}

func TestFoldersIn(t *testing.T) {
	t.Parallel()
	assert.Equal(t, map[string]string{"12": "/a/x-12", "13": "/b c"}, foldersIn("p12\nfcwd\nn/a/x-12\np13\nfcwd\nn/b c\n"))
	assert.Equal(t, map[string]string{"12": "/a"}, foldersIn("p12\nn/a\np13\nn/a/x-1"), "x-12, cut off")
	assert.Empty(t, foldersIn(""))
}
