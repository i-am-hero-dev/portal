package codelimits

import (
	"strings"
	"testing"
)

// The one file outside of storage packages that may start containers without a list entry.
func TestTests_TheQAWalks(t *testing.T) {
	t.Parallel()
	const night = "//go:build night\n\n"
	walks := "package runnercli\n\nimport \"iamhero.dev/pkg/dockertool\"\n\nfunc newRealStage(t *testing.T) { dockertool.SkipIfUnavailable(t) }\n" +
		"func (s *stage) assertNothingLeft() { dockertool.RunLeftovers() }\n" +
		"func TestA(t *testing.T) { newRealStage(t) }\nfunc TestB(t *testing.T) { newRealStage(t) }\n"
	for name, c := range map[string]struct {
		files map[string]string
		want  []string
	}{
		"as allowed":            {map[string]string{walkFile: night + walks}, nil},
		"without the night tag": {map[string]string{walkFile: walks}, []string{walkFile + " has 4"}},
		"another tag":           {map[string]string{walkFile: "//go:build integration\n\n" + walks}, []string{walkFile + " has 4"}},
		"one more":              {map[string]string{walkFile: night + walks + "func TestC(t *testing.T) { newRealStage(t) }\n"}, []string{walkFile + " has 5"}},
		"one less":              {map[string]string{walkFile: night + strings.Replace(walks, "func TestB(t *testing.T) { newRealStage(t) }\n", "", 1)}, []string{walkFile + " has 3"}},
		"another file with its helper": {map[string]string{walkFile: night + walks, "internal/runnercli/more_night_test.go": night + "package runnercli\n\nfunc TestC(t *testing.T) { newRealStage(t) }\n"},
			[]string{"internal/runnercli/more_night_test.go has 1"}},
		"the same name elsewhere": {map[string]string{"a/qa_docker_night_test.go": night + walks}, []string{"a/qa_docker_night_test.go has 4"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			said(t, tests(t, c.files), c.want)
		})
	}
}
