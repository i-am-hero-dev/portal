package runnercli

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const badByte, replaced = "\xff", "\ufffd"

func TestLedger_ANameThatJSONWouldChangeIsRefused(t *testing.T) {
	c := newClock()
	dir := t.TempDir()
	l := NewLedger(dir, c.now)
	key := filepath.Join(realTemp(), "drill-"+badByte)
	for _, in := range [][4]string{
		{"tempdir", key, "run-1", "run-1"},
		{"container", "a" + badByte, "run-1", "run-1"},
		{"temp" + badByte, tmpKey, "run-1", "run-1"},
		{"tempdir", tmpKey, "run" + badByte, "run-1"},
		{"tempdir", tmpKey, "run-1", "run" + badByte},
	} {
		assert.ErrorContains(t, registerErr(l.Register(in[0], in[1], in[2], in[3])), "not valid UTF-8", "%q", in)
	}
	rs, err := l.List()
	require.NoError(t, err)
	assert.Empty(t, rs)

	other := registered(t, l, "tempdir", filepath.Join(realTemp(), "drill-"+replaced), "run-2", "run-"+replaced)
	require.ErrorContains(t, l.Acquire(other, "run-"+badByte), "not valid UTF-8")
	assert.Equal(t, []string{"run-" + replaced}, entry(t, l).Holders, "no second holder came to look like it")
	require.NoError(t, l.Release(other, "run-"+replaced))
	c.add(25 * time.Hour)
	_, err = l.Reserve(other, day, "pid:"+badByte)
	require.ErrorContains(t, err, "not valid UTF-8")
	assert.Nil(t, entry(t, NewLedger(dir, c.now)).Reservation, "as a restarted process reads it")
	assert.Equal(t, []string{other}, dueIDs(t, l))
}

// A folder reached through a link has the name of its target.
func TestLedger_ALinkToSuchANameIsRefused(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "bad-"+badByte)
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Skipf("this file system takes no such name: %v", err)
	}
	link := filepath.Join(root, "via")
	require.NoError(t, os.Symlink(target, link))
	l := NewLedger(t.TempDir(), newClock().now)

	require.ErrorContains(t, registerErr(l.Register("tempdir", filepath.Join(link, "x"), "run-1", "run-1")), "not valid UTF-8")
	rs, err := l.List()
	require.NoError(t, err)
	assert.Empty(t, rs)
}
