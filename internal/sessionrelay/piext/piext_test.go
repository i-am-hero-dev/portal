package piext

import (
	"regexp"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInspect_States(t *testing.T) {
	st, _ := Inspect(nil)
	assert.Equal(t, Missing, st)

	st, _ = Inspect([]byte("export default () => {}\n"))
	assert.Equal(t, Foreign, st, "a file without our marker is not ours")

	st, v := Inspect(Rendered())
	assert.Equal(t, Current, st)
	assert.Equal(t, Version(), v)

	st, _ = Inspect(append(Rendered(), []byte("// my edit\n")...))
	assert.Equal(t, Modified, st, "marker present, body changed")

	old := []byte("// iamhero-pi-extension version 1 sha256:" + sum([]byte("old body\n")) + "\nold body\n")
	st, v = Inspect(old)
	assert.Equal(t, Older, st, "ours and untouched, another version")
	assert.Equal(t, 1, v)
}

// The extension answers ping with its own file version; it is a constant in
// the source, so it must not drift from the header the install guard reads.
func TestSource_ExtVersionMatchesHeader(t *testing.T) {
	m := regexp.MustCompile(`(?m)^const extVersion = (\d+);`).FindSubmatch(Source)
	require.NotNil(t, m)
	assert.Equal(t, strconv.Itoa(Version()), string(m[1]))
}
