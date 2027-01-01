package followup

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/taskkey"
)

func TestFollowUpTitle_NamesNoTask(t *testing.T) {
	for in, want := range map[string]string{
		"Runner checkers rate their findings":                                       "Review findings: Runner checkers rate their findings",
		"Review findings of DEMO-1333: Review findings of DEMO-1310: Checkers rate": "Review findings: Checkers rate",
		"Split DEMO-12 into two (DEMO-13)":                                          "Review findings: Split into two",
		"DEMO-7: the page is slow":                                                  "Review findings: the page is slow",
		"fix demo-1333":                                                             "Review findings: fix demo 1333",
		"fix _DEMO-1333":                                                            "Review findings: fix _DEMO 1333",
		"fix DEMO-1333_v2 or DEMO-1334a":                                            "Review findings: fix DEMO 1333_v2 or DEMO 1334a",
		"keep utf-8 and gpt-6":                                                      "Review findings: keep utf-8 and gpt-6",
	} {
		assert.Equal(t, want, followUpTitle(in, "DEMO-1"), in)
	}
	assert.Len(t, []rune(followUpTitle(strings.Repeat("я", 300), "DEMO-1")), maxTitle)
	cut := followUpTitle(strings.Repeat("a", 168)+" demo-1234567890", "DEMO-1")
	assert.Empty(t, taskkey.Find(cut, "DEMO"), cut)
}

func TestFile_AKeyedSourceTitleTiesNoTask(t *testing.T) {
	m, src := &mem{}, reviewed()
	src.Title = "fix demo-1333, _DEMO-1334 and DEMO-1335a"
	file(t, m, src, typo)
	got := m.tasks[0]
	assert.Empty(t, taskkey.Find(got.Title, "DEMO"), got.Title)
	assert.Equal(t, "https://hub.test/t/DEMO-1", got.Links[0].URL)
	assert.Contains(t, got.Description, "Reviews of DEMO-1 ")
}
