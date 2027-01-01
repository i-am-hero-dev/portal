package testtrain

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	taskmodel "iamhero.dev/internal/task/model"
)

var shaA = strings.Repeat("a1", 20)

const twoFailed = `Running 40 tests using 6 workers

  1) [chromium] › tasks.spec.ts:12:5 › tasks › adds a task ────────────

    Error: expect(locator).toBeVisible() failed

  2) [chromium] › inbox.spec.ts:7:5 › inbox › is empty ────────────

    Error: timed out

  2 failed
    [chromium] › tasks.spec.ts:12:5 › tasks › adds a task ────────────
    [chromium] › inbox.spec.ts:7:5 › inbox › is empty ────────────
  38 passed (4.1m)
`

func TestParseKinds(t *testing.T) {
	good := "kinds:\n  integration:\n    paths: ['**/*.go']\n    command: make it\n    limit: 30m\n  browser:\n    paths: ['*.templ']\n    command: make e2e\n    limit: 2h\n"
	got, err := ParseKinds([]byte(good))
	require.NoError(t, err)
	assert.Equal(t, []Kind{{Name: "browser", Paths: []string{"*.templ"}, Command: "make e2e", Limit: 2 * time.Hour}, {Name: "integration", Paths: []string{"**/*.go"}, Command: "make it", Limit: 30 * time.Minute}}, got)

	for name, change := range map[string][2]string{
		"unknown key": {"command: make it", "cmd: make it"}, "no command": {"command: make it", "command: ''"},
		"two lines": {"command: make it", `command: "make it\nrm x"`}, "long command": {"make it", strings.Repeat("x", 501)},
		"no paths": {"['**/*.go']", "[]"}, "absolute path": {"**/*.go", "/x"}, "bad glob": {"**/*.go", "[a"},
		"no unit": {"30m", "30"}, "too long": {"2h", "2h1s"}, "zero": {"30m", "0s"}, "part of a second": {"30m", "1500ms"},
		"upper case": {"browser:", "Browser:"}, "twice": {"browser:", "integration:"}, "other top key": {"kinds:", "kind:"},
	} {
		_, err = ParseKinds([]byte(strings.Replace(good, change[0], change[1], 1)))
		require.ErrorIs(t, err, ErrKinds, name)
	}
	for _, body := range []string{"", "kinds:", "kinds: {}", "- a", strings.Repeat("#", maxKindsFile+1)} {
		_, err = ParseKinds([]byte(body))
		require.ErrorIs(t, err, ErrKinds)
	}
}

func TestFailures(t *testing.T) {
	names := func(log string) []string {
		fs, _ := failures(log)
		out := make([]string, 0, len(fs))
		for _, f := range fs {
			out = append(out, f.Name)
		}
		return out
	}
	goLog := "--- FAIL: TestPrice (0.01s)\n    --- FAIL: TestPrice/zero (0.00s)\n        price_test.go:9: got 1\n--- FAIL: TestPriceList (0.1s)\n    list_test.go:3: empty\nFAIL\nFAIL\tacme/shop/price\t0.1s\nok  \tacme/shop/cart\t0.2s\nFAIL\tacme/shop/tax [build failed]\n"
	assert.Equal(t, []string{"TestPrice/zero", "TestPriceList", "acme/shop/tax [build failed]"}, names(goLog))
	fs, _ := failures(goLog)
	assert.Equal(t, []string{"        price_test.go:9: got 1"}, fs[0].Lines)

	assert.Equal(t, []string{"[chromium] › tasks.spec.ts:12:5 › tasks › adds a task", "[chromium] › inbox.spec.ts:7:5 › inbox › is empty"}, names(twoFailed))
	flaky := strings.Replace(twoFailed, "  2 failed\n", "  1 failed\n", 1)
	flaky = strings.Replace(flaky, "    [chromium] › inbox.spec.ts:7:5 › inbox › is empty ────────────\n  38", "  1 flaky\n    [chromium] › inbox.spec.ts:7:5 › inbox › is empty ────────────\n  38", 1)
	assert.Equal(t, []string{"[chromium] › tasks.spec.ts:12:5 › tasks › adds a task"}, names(flaky), "it passed on a retry")
	assert.Equal(t, names(twoFailed), names(strings.ReplaceAll(twoFailed, "  1) ", "\x1b[31m  1) ")))

	assert.Empty(t, names("PASS\nok  \tacme/shop\t0.1s\nlog: --- FAIL is a word"))
	many := ""
	for i := range maxFailures + 2 {
		many += "--- FAIL: Test" + strings.Repeat("A", i+1) + " (0s)\n"
	}
	got, more := failures(many)
	assert.Len(t, got, maxFailures)
	assert.Equal(t, 2, more)
}

// What a program under test prints stays inside the code of the comment.
func TestComment_OutputIsOnlyText(t *testing.T) {
	now := time.Now().UTC()
	j := &Job{Kind: "unit", SHA: shaA, State: Failed, Log: "```\n# title @alice\n" + strings.Repeat("é", 300), StartedAt: &now, EndedAt: &now}
	got := comment(j, "https://hero.example/x")
	assert.Contains(t, got, "names no failed test")
	assert.Contains(t, got, "\n```\n'''\n# title @alice\n")
	assert.True(t, utf8.ValidString(got))

	j.Log = ""
	for i := range maxFailures + 5 {
		j.Log += "--- FAIL: Test" + strings.Repeat("A", i+1) + strings.Repeat("y", 400) + " (0s)\n" + strings.Repeat(strings.Repeat("`", 5000)+"\n", 9)
	}
	got = comment(j, "https://hero.example/x")
	assert.Contains(t, got, "and 5 more.")
	assert.Less(t, len(got), taskmodel.MaxCommentBodyLength)
	assert.Equal(t, 2*maxFailures, strings.Count(got, "```"), "only our own fences")
}
