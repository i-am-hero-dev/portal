package push

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func write(t *testing.T, dir, rel, body string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o750))
	require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
}

func TestScan_NothingIsPushedWithoutAnIncludeList(t *testing.T) {
	_, _, err := Scan(t.TempDir(), Filter{})
	require.ErrorContains(t, err, "--include")
}

func TestScan_RejectsAnIncludeOutsideTheSource(t *testing.T) {
	for _, bad := range []string{"", ".", "..", "../x", "a\\b"} {
		_, _, err := Scan(t.TempDir(), Filter{Include: []string{bad}})
		require.Error(t, err, bad)
	}
}

func TestScan_SendsOnlyIncludedFilesAndSkipsTheRest(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "docs/a.md", "alpha")
	write(t, dir, "docs/deep/b.md", "beta")
	write(t, dir, "docs/.hidden/c.md", "no")
	write(t, dir, "docs/.env.local", "SECRET=1")
	write(t, dir, "docs/.git", "x")
	write(t, dir, "docs/.DS_Store", "x")
	write(t, dir, "docs/notes.tmp", "tmp")
	write(t, dir, "other/z.md", "outside")
	require.NoError(t, os.Symlink("a.md", filepath.Join(dir, "docs", "link.md")))

	m, skipped, err := Scan(dir, Filter{Include: []string{"docs"}, Exclude: []string{"*.tmp"}})
	require.NoError(t, err)
	assert.Len(t, m, 2)
	assert.Equal(t, int64(5), m["docs/a.md"].Size)
	assert.Equal(t, "8ed3f6ad685b959ead7022518e1af76cd816f8e8ec7ccdda1ed4018e8f2223f8", m["docs/a.md"].SHA256)
	assert.Contains(t, m, "docs/deep/b.md")

	reasons := map[string]string{}
	for _, s := range skipped {
		reasons[s.Path] = s.Reason
	}
	assert.Equal(t, "symbolic link", reasons["docs/link.md"])
	assert.Equal(t, "excluded by a pattern", reasons["docs/notes.tmp"])
	assert.Contains(t, reasons["docs/.env.local"], "never served")
	assert.Contains(t, reasons["docs/.git"], "never served")
	assert.Equal(t, "hidden file", reasons["docs/.DS_Store"])
	assert.NotContains(t, reasons, "other/z.md", "files outside the include list are not even mentioned")
}

func TestScan_IncludeCanNameASingleFileInsideAFolder(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "docs/a.md", "a")
	write(t, dir, "docs/b.md", "b")
	m, _, err := Scan(dir, Filter{Include: []string{"docs/a.md"}})
	require.NoError(t, err)
	assert.Len(t, m, 1)
	assert.Contains(t, m, "docs/a.md")
}

func TestScan_ABigFileIsSkippedWithAReason(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "d/big.bin", strings.Repeat("x", 100))
	write(t, dir, "d/small.md", "s")
	m, skipped, err := Scan(dir, Filter{Include: []string{"d"}, MaxFileBytes: 10})
	require.NoError(t, err)
	assert.Len(t, m, 1)
	require.Len(t, skipped, 1)
	assert.Equal(t, "d/big.bin", skipped[0].Path)
}

func TestScan_ASymlinkedFolderIsNotWalked(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	write(t, outside, "secret.md", "s")
	write(t, dir, "d/a.md", "a")
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, "d", "out")))
	m, _, err := Scan(dir, Filter{Include: []string{"d"}})
	require.NoError(t, err)
	assert.Len(t, m, 1, "nothing behind the link is read")
}

func TestDiff(t *testing.T) {
	local := Manifest{"a": {SHA256: "1"}, "b": {SHA256: "2"}, "c": {SHA256: "3"}}
	remote := Manifest{"a": {SHA256: "1"}, "b": {SHA256: "old"}, "gone": {SHA256: "9"}, "alsogone": {SHA256: "8"}}
	pl := Diff(local, remote)
	assert.Equal(t, []string{"b", "c"}, pl.Upload, "changed and missing files, sorted")
	assert.Equal(t, []string{"alsogone", "gone"}, pl.Delete)
	assert.Empty(t, Diff(local, local).Upload)
}
