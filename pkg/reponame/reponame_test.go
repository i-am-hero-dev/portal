package reponame_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/reponame"
)

func TestValid(t *testing.T) {
	for in, want := range map[string]bool{
		"acme/app": true, "a/b": true, "a.b/c_d-e": true, "acme/app.git": true,
		".": false, "..": false, "./x": false, "x/.": false, "../x": false, "x/..": false, "../..": false,
		"": false, "acme": false, "acme/": false, "/app": false, "a/b/c": false, "a b/c": false,
		"a\x00/b": false, "a/b\n": false, "acme/app?x=1": false, "ac:me/app": false,
	} {
		assert.Equal(t, want, reponame.Valid(in), "Valid(%q)", in)
	}
	long := make([]byte, 101)
	for i := range long {
		long[i] = 'a'
	}
	assert.False(t, reponame.Valid(string(long)+"/x"))
	assert.False(t, reponame.ValidPart("."))
	assert.False(t, reponame.ValidPart(".."))
	assert.True(t, reponame.ValidPart("app"))
}
