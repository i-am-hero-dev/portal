package model

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseScenario(t *testing.T) {
	ok := "Scenario: login works\n  Given a user\n  When they sign in\n  Then they see the inbox"
	for name, tc := range map[string]struct {
		text, tag, url, err string
	}{
		"untagged is manual":  {text: ok, tag: "manual"},
		"ui":                  {text: "@ui\n" + ok, tag: "ui"},
		"test with name":      {text: "@test\n" + ok + "\n  test: TestLogin", tag: "test"},
		"command with expect": {text: "@command\n" + ok + "\n  expect: \"0 issues\"", tag: "command"},
		"prod":                {text: "@prod\nScenario: up\n  Then GET https://iamhero.dev/healthz\n  expect status 200", tag: "prod", url: "https://iamhero.dev/healthz"},
		"prod body":           {text: "@prod\nScenario: up\nThen it answers\nGET https://iamhero.dev/\nexpect body contains \"iamhero\"", tag: "prod", url: "https://iamhero.dev/"},
		"ci":                  {text: "@ci\n" + ok + "\ncheck: build", tag: "ci"},
		"same tag twice":      {text: "@ui @ui\n" + ok, tag: "ui"},
		"empty":               {text: "  ", err: "empty"},
		"no scenario line":    {text: "Given x\nThen y", err: `"Scenario: <name>"`},
		"no then":             {text: "Scenario: x\nGiven y", err: `"Then"`},
		"two scenarios":       {text: ok + "\nScenario: again\nThen z", err: "one Scenario per entry"},
		"unknown tag":         {text: "@smoke\n" + ok, err: "unknown tag"},
		"two tags":            {text: "@ui @test\n" + ok, err: "one validation tag"},
		"prod without expect": {text: "@prod\nScenario: up\nThen GET https://iamhero.dev/", err: "@prod scenario needs"},
		"prod http":           {text: "@prod\nScenario: up\nThen ok\nGET http://iamhero.dev/\nexpect status 200", err: "https only"},
		"ci without check":    {text: "@ci\n" + ok, err: "check:"},
		"bad expect":          {text: "@command\n" + ok + "\nexpect: 0 issues", err: `expect: "<text>"`},
		"too long":            {text: ok + strings.Repeat("x", MaxScenarioChars), err: "longer than"},
		"tag after scenario":  {text: ok + "\n@ui", tag: "manual"},
	} {
		t.Run(name, func(t *testing.T) {
			p, err := ParseScenario(tc.text)
			if tc.err != "" {
				require.ErrorContains(t, err, tc.err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.tag, p.Tag)
			require.Equal(t, tc.url, p.URL)
		})
	}
}
