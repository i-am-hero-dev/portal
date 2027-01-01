package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
	"iamhero.dev/pkg/testfiles"
)

// The project's own verify commands, with a go that only writes down how it was
// called: which of them run the tests follows the tier, build and vet always run.
func TestRunYAML_TestsFollowTheTier(t *testing.T) {
	raw, err := os.ReadFile("../../.iamhero/run.yaml")
	require.NoError(t, err)
	var rc Recipe
	require.NoError(t, yaml.Unmarshal(raw, &rc))

	const changed = `case "$*" in "run ./scripts/testchanged"*) echo ./internal/release ;; esac`
	for name, tc := range map[string]struct{ scope, testchanged, tests string }{
		"no tests needed":                  {"none", changed, ""},
		"the tier's own command":           {"command", changed, ""},
		"the tier does not say":            {"", changed, "test -short ./internal/release"},
		"a word this recipe does not know": {"later", changed, "test -short ./internal/release"},
		"no Go test sees the change":       {"", "", ""},
		"what changed cannot be told":      {"", `case "$*" in "run ./scripts/testchanged"*) exit 1 ;; esac`, "test -short ./..."},
	} {
		t.Run(name, func(t *testing.T) {
			bin, calls := t.TempDir(), filepath.Join(t.TempDir(), "calls")
			put := func(tool, body string) {
				testfiles.WriteProgram(t, filepath.Join(bin, tool), []byte("#!/bin/sh\n"+body+"\n"))
			}
			put("go", `echo "$*" >> "`+calls+`"`+"\n"+tc.testchanged)
			put("golangci-lint", "exit 0")
			t.Setenv("PATH", bin+":/usr/bin:/bin")

			v := &verifier{CacheDir: t.TempDir()}
			res := VerifyResult{Pass: true}
			var rep strings.Builder
			p := &VerifyPlan{Folder: t.TempDir(), Where: WhereHost, TierTests: tc.scope}
			require.NoError(t, v.commands(context.Background(), p, rc.Verify.Commands, &res, &rep))
			require.True(t, res.Pass, rep.String())

			got, err := os.ReadFile(calls) //nolint:gosec // written by the stub
			require.NoError(t, err)
			assert.Contains(t, string(got), "build ./...\n")
			assert.Contains(t, string(got), "vet ./...\n")
			var tests []string
			for line := range strings.Lines(string(got)) {
				if strings.HasPrefix(line, "test ") {
					tests = append(tests, strings.TrimSpace(line))
				}
			}
			assert.Equal(t, tc.tests, strings.Join(tests, "\n"))
		})
	}
}

func TestVerify_CommandsSeeTheTierTests(t *testing.T) {
	p := &VerifyPlan{Folder: t.TempDir(), Where: WhereHost, TierTests: "none"}
	v := &verifier{CacheDir: t.TempDir()}
	out, code, err := v.one(context.Background(), p, `echo "[$IAMHERO_TIER_TESTS]"`)
	require.NoError(t, err)
	require.Zero(t, code)
	assert.Equal(t, "[none]\n", out)
	assert.Contains(t, v.containerArgs(p, "true", "box"), "IAMHERO_TIER_TESTS=none")
}
