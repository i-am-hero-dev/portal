package codelimits

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAdded(t *testing.T) {
	long := func(path, n string) string {
		return "rule: " + path + " has " + n + " lines, the limit is 255: split it by responsibility"
	}
	comment := func(line string) string {
		return "rule: a.go:" + line + ": the comment names the task DEMO-12: say why in words, the key goes into the commit message"
	}
	base := []string{long("v1/a.go", "300"), comment("3")}
	merged := []string{long("v1/a.go", "320"), long("v1/a.go", "321"), long("v2/a.go", "300"), comment("9"), "rule: a.go has 2 tests on a server, 1 allowed: x"}
	assert.Equal(t, []string{merged[1], merged[2], merged[4]}, Added(merged, base))
	assert.Empty(t, Added(base, base))
	assert.Equal(t, []string{comment("1")}, Added([]string{comment("1"), comment("3")}, []string{comment("3")}))
	size := func(line, n string) string {
		return "rule: a.go:" + line + ": comment has " + n + " lines, longest 90 characters; limit 3 lines of 100 characters"
	}
	listed := func(n string) string {
		return "rule: internal/codelimits/long_files.txt: v1/a.go " + n + ": this list only shrinks, split the file"
	}
	assert.Empty(t, Added([]string{size("9", "5"), listed("320")}, []string{size("2", "4"), listed("300")}))
	assert.Equal(t, `a\nrule: b\\n\t`, OneLine("a\nrule: b\\n\t"))
}

// Two paths that differ in one byte that is no UTF-8 stay two, and so does each from the
// letter that stands for such a byte and from the text of its escape.
func TestOneLine_BytesThatAreNoUTF8(t *testing.T) {
	names := []string{"a\x80.go", "a\x81.go", "a\ufffd.go", `a\x80.go`, "a\u0080.go"}
	want := []string{`a\x80.go`, `a\x81.go`, "a\ufffd.go", `a\\x80.go`, `a\u0080.go`}
	for i, name := range names {
		assert.Equal(t, want[i], OneLine(name))
	}
	long := func(path string) string {
		return OneLine(path + " has 300 lines, the limit is 255: split it by responsibility")
	}
	assert.Equal(t, []string{long("a\x81.go")}, Added([]string{long("a\x81.go")}, []string{long("a\x80.go")}))
}
