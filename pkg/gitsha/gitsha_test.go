package gitsha_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/gitsha"
)

func TestFull(t *testing.T) {
	ok := strings.Repeat("a1", 20)
	assert.True(t, gitsha.Full(ok))
	for name, in := range map[string]string{
		"empty": "", "short": ok[:7], "one short": ok[:39], "one long": ok + "0",
		"upper case": strings.ToUpper(ok), "not hex": strings.Repeat("g", 40),
		"newline": ok + "\n", "space": " " + ok[1:], "option": "--" + ok[2:],
	} {
		assert.False(t, gitsha.Full(in), name)
	}
}
