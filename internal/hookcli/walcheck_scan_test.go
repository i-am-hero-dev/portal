package hookcli

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// walPush is a command around the push that walRepo made at 10:00:05.
var walPush = bashLines("git push -q origin main", 10*time.Second, "", "{}")

// bashLines are the two transcript lines of a command started at 10:00:00.
// extra goes into the result block, result is what Claude Code adds to it.
func bashLines(command string, took time.Duration, extra, result string) string {
	cmd, _ := json.Marshal(command)
	end := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC).Add(took).Format(time.RFC3339Nano)
	return `{"type":"assistant","timestamp":"2026-12-19T10:00:00Z","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":` + string(cmd) + `}}]}}` + "\n" +
		`{"type":"user","timestamp":"` + end + `","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":""` + extra + `}]},"toolUseResult":` + result + `}`
}

// walRepo makes dir a repo that pushed once, at 2026-12-19 10:00:05 UTC.
func walRepo(t *testing.T, dir string) {
	t.Helper()
	remote := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q", "--bare", remote},
		{"init", "-q", "-b", "main", dir},
		{"-C", dir, "remote", "add", "origin", remote},
		{"-C", dir, "commit", "-q", "--allow-empty", "-m", "x"},
		{"-C", dir, "push", "-q", "origin", "main"},
		{"-C", dir, "push", "-q", "--dry-run", "origin", "main:other"},
	} {
		cmd := exec.Command("git", args...) //nolint:gosec // fixed arguments
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=alice", "GIT_AUTHOR_EMAIL=alice@example.com",
			"GIT_COMMITTER_NAME=alice", "GIT_COMMITTER_EMAIL=alice@example.com", "GIT_COMMITTER_DATE=2026-12-19T10:00:05Z")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}
}

// What happened decides, not the text of the command.
func TestLastWALEvent(t *testing.T) {
	repo := t.TempDir()
	walRepo(t, repo)
	const failed, bg, sec = `,"is_error":true`, `{"backgroundTaskId":"b1"}`, time.Second
	const seen = `"Error: Exit code 1\nTo github.com:acme/demo.git\n   1a2b3c4..5d6e7f8  main -> main"`
	const upToDate = `{"stdout":"","stderr":"To github.com:acme/demo.git\n   1a2b3c4..5d6e7f8  main -> main\nEverything up-to-date"}`
	ended := func(at, status, code string) string {
		text, _ := json.Marshal("<task-notification>\n<task-id>b1</task-id>\n<tool-use-id>t1</tool-use-id>\n<status>" + status +
			"</status>\n<summary>Background command \"x\" " + status + code + "</summary>\n</task-notification>")
		return "\n" + `{"type":"queue-operation","operation":"enqueue","timestamp":"2026-12-19T` + at + `Z","content":` + string(text) + `}`
	}
	const ok = " (exit code 0)"
	bgPush, bgDeploy := bashLines("make test && git push", sec, "", bg), bashLines("make deploy > d.log", sec, "", bg)
	report := `teammate-message idle_notification Story 1.2 is built`
	for name, c := range map[string]struct{ lines, want string }{
		"quiet push":                {walPush, "push"},
		"push, then the call fails": {bashLines("git push; false", 9*sec, failed, seen), "push"},
		"one push, one up to date":  {bashLines("git push; git push --tags", 9*sec, "", upToDate), "push"},
		"push, deploy fails":        {bashLines("git push && make deploy", 90*sec, failed, seen), "push"},
		"push and deploy":           {bashLines("git push && make deploy", 90*sec, "", "{}"), "deploy"},
		"push in the background":    {bgPush + ended("10:09:00", "completed", ok), "push"},
		"background push runs":      {bgPush, ""},
		"background push failed":    {bgPush + ended("10:09:00", "failed", " with exit code 1"), ""},
		"ended before the push":     {bashLines("rg 'git push' docs", sec, "", "{}"), ""},
		// Another session pushed during the next ones.
		"search for push":           {bashLines("rg 'git push' docs", 7*sec, "", "{}"), ""},
		"dry run":                   {bashLines("git push --dry-run origin main", 7*sec, "", "{}"), ""},
		"push not reached":          {bashLines("false && git push", 7*sec, failed, `"Error: exit code 1"`), ""},
		"push skipped, then fine":   {bashLines("false && git push; echo $?", 7*sec, "", "{}"), ""},
		"push in a dead branch":     {bashLines("sleep 6; if false; then git push; fi", 7*sec, "", "{}"), ""},
		"deploy in a dead branch":   {bashLines("sleep 6; if false; then make deploy; fi", 7*sec, "", "{}"), ""},
		"push refused":              {bashLines("git push", 7*sec, failed, `"Error: exit code 1"`), ""},
		"nothing to push":           {bashLines("git push; date", 7*sec, "", `{"stdout":"","stderr":"Everything up-to-date"}`), ""},
		"not about a push":          {bashLines("make test", 60*sec, "", "{}"), ""},
		"pull request merged":       {bashLines("gh pr merge 5 --squash", 3*sec, "", "{}"), "merge"},
		"merge refused":             {bashLines("gh pr merge 5 --squash", 3*sec, failed, `"Error: exit code 1"`), ""},
		"merge when it is green":    {bashLines("gh pr merge 5 --auto", 3*sec, "", "{}"), ""},
		"merge of a branch here":    {bashLines("git merge origin/main", 3*sec, "", "{}"), ""},
		"deploy":                    {bashLines("cd x && make deploy", 90*sec, "", "{}"), "deploy"},
		"deploy in the background":  {bgDeploy + ended("10:03:00", "completed", ok), "deploy"},
		"background deploy runs":    {bgDeploy, ""},
		"background deploy failed":  {bgDeploy + ended("10:03:00", "failed", " with exit code 2"), ""},
		"background deploy, code 1": {bgDeploy + ended("10:03:00", "completed", " (exit code 1)"), ""},
		"background deploy stopped": {bgDeploy + ended("10:03:00", "killed", ""), ""},
		"end of another command":    {bgDeploy + strings.ReplaceAll(ended("10:03:00", "completed", ok), "t1", "t2"), ""},
		"deploy failed":             {bashLines("make deploy", 90*sec, failed, `"Error: exit code 2"`), ""},
		"deploy failed in a pipe":   {bashLines("make deploy | tail -5", 90*sec, "", `{"stdout":"x\nmake: *** [deploy] Error 1"}`), ""},
		"deploy not reached":        {bashLines("false && make deploy; echo done", sec, "", "{}"), ""},
		"deploy help":               {bashLines("make deploy --help", 9*sec, "", "{}"), ""},
		"no result":                 {strings.SplitAfter(walPush, "\n")[0], ""},
		"report":                    {`{"type":"user","message":{"content":"` + report + `"}}`, "teammate report"},
		"report in block":           {`{"type":"user","message":{"content":[{"type":"text","text":"` + report + `"}]}}`, "teammate report"},
		"quoted by agent":           {`{"type":"assistant","message":{"content":[{"type":"text","text":"` + report + `"}]}}`, ""},
		"odd block first":           {strings.Replace(walPush, `[{"type":"tool_use"`, `[{"type":"tool_use","input":{"command":5}},{"type":"tool_use"`, 1), "push"},
		"broken line":               {`{"type":"assistant" git push`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			tr := filepath.Join(t.TempDir(), "t.jsonl")
			writeLines(t, tr, c.lines)
			ev, err := lastWALEvent(context.Background(), repo, tr)
			require.NoError(t, err)
			if c.want == "" {
				assert.Nil(t, ev)
				return
			}
			require.NotNil(t, ev)
			assert.Equal(t, c.want, ev.what)
		})
	}
}

// The time asked about is when it happened: an entry written while a
// background deploy still ran does not cover its result, and one written after
// a push does, although the command went on.
func TestLastWALEvent_TimeOfTheEvent(t *testing.T) {
	repo := t.TempDir()
	walRepo(t, repo)
	const end = "\n" + `{"type":"queue-operation","operation":"enqueue","timestamp":"2026-12-19T10:03:00Z","content":"<task-notification><tool-use-id>t1</tool-use-id><status>completed</status><summary>x (exit code 0)</summary>"}`
	for command, want := range map[string]string{"make deploy": "10:03:00", "git push && sleep 170": "10:00:05", "git push && make deploy": "10:03:00"} {
		tr := filepath.Join(t.TempDir(), "t.jsonl")
		writeLines(t, tr, bashLines(command, time.Second, "", `{"backgroundTaskId":"b1"}`)+end)
		ev, err := lastWALEvent(context.Background(), repo, tr)
		require.NoError(t, err)
		require.NotNil(t, ev, command)
		assert.Equal(t, want, ev.at.Format(time.TimeOnly), command)
	}
}

// Only a push to the main branch asks for an entry, by whatever name the remote
// has it; the push of a work branch does not.
func TestPushTimes_OnlyOfTheMainBranch(t *testing.T) {
	repo := t.TempDir()
	walRepo(t, repo)
	git := func(args ...string) {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput() //nolint:gosec // arguments of the test
		require.NoError(t, err, string(out))
	}
	require.Len(t, pushTimes(t.Context(), repo), 1)
	git("push", "-q", "origin", "main:hero/DEMO-1", "main:trunk", "main:hero/main")
	require.Len(t, pushTimes(t.Context(), repo), 1, "work branches")
	git("remote", "set-head", "origin", "trunk")
	require.Len(t, pushTimes(t.Context(), repo), 2, "the main branch of this remote is trunk")
}

// Two pushes while one command ran: an entry written between them must not
// hide the second.
func TestBashCall_TheLastPushCounts(t *testing.T) {
	start := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return start.Add(time.Duration(m) * time.Minute) }
	ev := bashCall{start: start, push: true}.event(callResult{end: at(9)}, []time.Time{at(-1), at(1), at(8), at(10)})
	require.NotNil(t, ev)
	assert.Equal(t, at(8), ev.at)
}
