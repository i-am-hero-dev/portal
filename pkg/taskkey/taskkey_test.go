package taskkey

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFind(t *testing.T) {
	cases := []struct {
		text, project string
		want          []string
	}{
		{"feature/hero-33-global-hooks", "HERO", []string{"HERO-33"}},
		{"fix: HERO-1,HERO-2 and HERO-1 again", "HERO", []string{"HERO-1", "HERO-2"}},
		{"CVE-2024 SUPERHERO-5 HERO-1234567890", "HERO", nil},
		{"", "HERO", nil},
		{"HERO-1", "", nil},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, Find(c.text, c.project), c.text)
	}
	assert.Equal(t, "HERO-33", First("feature/HERO-33-x HERO-34", "hero"))
	assert.Empty(t, First("main", "HERO"))
}

// Branch names, the cases git hooks routing relied on before (HERO-33).
func TestFirst_BranchNames(t *testing.T) {
	cases := map[string]string{
		"feature/HERO-33-global-hooks": "HERO-33",
		"hero-7":                       "HERO-7",
		"HERO-12":                      "HERO-12",
		"main":                         "",
		"fix/OTHER-3":                  "",
		"xHERO-4":                      "",
		"HERO-":                        "",
	}
	for branch, want := range cases {
		assert.Equal(t, want, First(branch, "HERO"), branch)
	}
}

func TestMask(t *testing.T) {
	assert.Equal(t, "fix HERO 5,HERO 2 for HERO-1, not CVE-2024 or SUPERHERO-5", Mask("fix HERO-5,HERO-2 for HERO-1, not CVE-2024 or SUPERHERO-5", "HERO", "HERO-1"))
	assert.Empty(t, Find(Mask("hero-5 HERO-6", "HERO", "HERO-1"), "HERO"))
	assert.Equal(t, "x HERO-1", Mask("x HERO-1", "", ""))
}
