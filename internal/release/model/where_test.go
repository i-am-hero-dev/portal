package model

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAboutCommit(t *testing.T) {
	ran, built := strings.Repeat("a", 40), strings.Repeat("b", 40)
	for check, want := range map[string][2]string{
		"tests":                      {"tests", ran},
		"Playwright shard 1":         {"Playwright shard 1", ran},
		"release-build " + built:     {"release-build", built},
		"release-build " + built[:8]: {"release-build " + built[:8], ran},
		built:                        {built, ran},
		"release-build ":             {"release-build ", ran},
	} {
		name, sha := AboutCommit(check, ran)
		assert.Equal(t, want, [2]string{name, sha}, check)
	}
}

func TestLine_Where(t *testing.T) {
	l := &Line{Production: "bbbbbbb2", Base: "bbbbbbb2", Head: "ccccccc3", Heads: []string{"aaaaaaa1", "bbbbbbb2", "ccccccc3", "ddddddd4"}, Total: 1, Commits: []Commit{{SHA: "ccccccc3"}}, Shipped: []string{"bbbbbbb2", "aaaaaaa1"}, ShippedIn: "bbbbbbb2"}
	for sha, want := range map[string]string{
		"aaaaaaa1": WhereReleased, "bbbbbbb2": WhereProduction, "ccccccc3": WhereWaiting,
		"ddddddd4": WhereUnknown, // pushed after the last read
		"eeeeeee5": WhereUnknown,
	} {
		assert.Equal(t, want, l.Where(sha), sha)
	}
	l.ShippedIn = "aaaaaaa1"
	assert.Equal(t, WhereUnknown, l.Where("aaaaaaa1"), "read for the production before")
}

func TestLine_Resolve(t *testing.T) {
	l := &Line{Production: "bbbbbbb2", Heads: []string{"aaaaaaa1", "aaaaaaa2", "bbbbbbb2"}}
	got, err := l.Resolve(" BBBBBBB ")
	require.NoError(t, err)
	assert.Equal(t, "bbbbbbb2", got)
	for _, bad := range []string{"", "bbb", "aaaaaaa", "fffffff"} {
		_, err = l.Resolve(bad)
		assert.Error(t, err, bad)
	}
}
