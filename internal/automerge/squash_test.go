package automerge

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	taskmodel "iamhero.dev/internal/task/model"
)

var squashTask = &taskmodel.Task{Key: "DEMO-1", Title: "The cart forgets what DEMO-7 put in", Type: taskmodel.TypeBug}

const (
	fixCommit = "fix(cart): keep items after a reload (DEMO-1)\n\nThe cart was read once.\n\nWhy: a reload emptied it,\nas seen in DEMO-7.\nExpected: the items stay.\n\nDrops-Other: DEMO-7 moved\n"
	featEntry = "feat(cart): show the total (DEMO-1)\n\nWhy: nobody saw it.\nExpected: a line under the cart.\nCo-authored-by: Bob <bob@example.com>\n"
)

func TestSquashMessage(t *testing.T) {
	tests := map[string]struct {
		commits     []Commit
		title, body string
	}{
		"one commit": {
			commits: []Commit{{Message: fixCommit}},
			title:   "fix(cart): keep items after a reload (DEMO-1) (#2)",
			body:    "Why: a reload emptied it,\nas seen in DEMO 7.\nExpected: the items stay.",
		},
		"the feat leads, a merge and a commit without a type say nothing": {
			commits: []Commit{{Message: fixCommit}, {Message: "Merge branch 'main'"}, {Message: "chore: from main", Merge: true}, {Message: "wip"}, {Message: featEntry}, {Message: "test(cart): more"}},
			title:   "feat(cart): show the total (DEMO-1) (#2)",
			body: "Why: nobody saw it.\nExpected: a line under the cart.\n\n" +
				"- fix(cart): keep items after a reload\n  Why: a reload emptied it,\n  as seen in DEMO 7.\n  Expected: the items stay.\n\n- test(cart): more",
		},
		"no type anywhere": {
			commits: []Commit{{Message: "wip"}},
			title:   "fix: The cart forgets what DEMO 7 put in (DEMO-1) (#2)",
			body:    "Why: The cart forgets what DEMO 7 put in\nExpected: what DEMO-1 asks for.",
		},
		"reasons on the next line, key in front, breaking": {
			commits: []Commit{{Message: "[DEMO-1] fix(api)!: drop v1\r\n\r\nWhy:\r\nnobody calls it\r\n# a comment\r\nExpected: 404"}},
			title:   "fix(api)!: drop v1 (DEMO-1) (#2)",
			body:    "Why: nobody calls it\nExpected: 404",
		},
		"docs need no reason, a mark to skip CI goes": {
			commits: []Commit{{Message: "docs: a word [skip ci]\n\nWhy: x [Skip-Checks]"}},
			title:   "docs: a word (DEMO-1) (#2)",
			body:    "Why: x",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got := squashMessage(squashTask, 2, tt.commits)
			assert.Equal(t, tt.title, got.Title)
			assert.Equal(t, tt.body, got.Body)
			passesTheHook(t, got)
		})
	}
}

// A title that is too long loses the end of its summary, or its scope, and stays
// a title that the hook reads.
func TestSquashMessage_LongTitles(t *testing.T) {
	x, words := strings.Repeat("x", 120), strings.Repeat("слово ", 60)
	const why = "\n\nWhy: a\nExpected: b"
	for msg, want := range map[string]string{
		"fix(" + x + "): short" + why:    "fix: short (DEMO-1) (#2)",
		"feat(" + x + ")!: short" + why:  "feat!: short (DEMO-1) (#2)",
		"fix(cart): " + words + why:      "fix(cart): " + strings.TrimSpace(strings.Repeat("слово ", 18)) + "… (DEMO-1) (#2)",
		"fix(cart)!: " + x + x + why:     "fix(cart)!: " + x[:107] + "… (DEMO-1) (#2)",
		"fix(" + x + "): " + x + x + why: "fix: " + x[:114] + "… (DEMO-1) (#2)",
		"docs(" + x[:52] + "): " + x + x: "docs(" + x[:52] + "): " + x[:59] + "… (DEMO-1) (#2)",
		"docs(" + x[:53] + "): short":    "docs: short (DEMO-1) (#2)",
	} {
		got := squashMessage(squashTask, 2, []Commit{{Message: msg}})
		assert.Equal(t, want, got.Title)
		passesTheHook(t, got)
	}
	// Titles of tasks are free text.
	for _, title := range []string{"[skip ci]", words, x + x} {
		passesTheHook(t, squashMessage(&taskmodel.Task{Key: "DEMO-1", Title: title, Type: taskmodel.TypeBug}, 2, nil))
	}
}

// passesTheHook runs the commit hook of this repo over the message, in a repo of
// its own as the CI check does.
func passesTheHook(t *testing.T, m Message) {
	t.Helper()
	hook, err := os.ReadFile("../../.githooks/commit-msg")
	if os.IsNotExist(err) {
		t.Skip("this copy of the repo has no commit hook")
	}
	require.NoError(t, err)
	conf, err := os.ReadFile("../../.git-dod.conf")
	require.NoError(t, err)
	dir := t.TempDir()
	for name, data := range map[string][]byte{"commit-msg": hook, ".git-dod.conf": conf, "MSG": []byte(m.Title + "\n\n" + m.Body + "\n")} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), data, 0o600))
	}
	for _, cmd := range []*exec.Cmd{exec.CommandContext(t.Context(), "git", "init", "-q"), exec.CommandContext(t.Context(), "bash", "commit-msg", "MSG")} {
		cmd.Dir = dir
		out, runErr := cmd.CombinedOutput()
		require.NoError(t, runErr, "%s: %s", m.Title, out)
	}
}

func TestSquashMessage_KeepsWhereAContributionIsFrom(t *testing.T) {
	const from = "Contribution from @bob in acme/public#12.\n"
	const trailers = "Imported-from: #12\nSigned-off-by: Bob <bob@example.com>\nCo-authored-by: Bob <bob@example.com>"
	commits := []Commit{
		{Message: "fix(cart): keep items (DEMO-1)\n\n" + from + "\nWhy: lost.\nExpected: kept.\n" + trailers + "\n"},
		{Message: featEntry}, // a co-author of a commit that is not imported stays out, as before
	}
	want := "\n\n" + from + trailers
	for _, got := range []Message{squashMessage(squashTask, 2, commits), BranchMessage("DEMO-1", 2, commits)} {
		assert.True(t, strings.HasSuffix(got.Body, want), got.Body)
		assert.Equal(t, 1, strings.Count(got.Body, "Co-authored-by"))
		passesTheHook(t, got)
	}
}

// With reasons in the commits the check reads what the merge sends. Without them
// the merge takes the task's title, and the check shows that something is missing.
func TestBranchMessage(t *testing.T) {
	for name, commits := range map[string][]Commit{
		"one":  {{Message: fixCommit}},
		"more": {{Message: fixCommit}, {Message: "wip"}, {Message: "chore: x", Merge: true}, {Message: featEntry}},
	} {
		assert.Equal(t, squashMessage(squashTask, 2, commits), BranchMessage("DEMO-1", 2, commits), name)
	}
	assert.Equal(t, Message{Title: "fix: a (DEMO-1) (#2)"}, BranchMessage("DEMO-1", 2, []Commit{{Message: "fix: a"}}))
	assert.Equal(t, Message{Title: "docs: a (#2)"}, BranchMessage("", 2, []Commit{{Message: "docs: a"}}))
	assert.Equal(t, Message{Title: "without a type: Merge all (#2)"}, BranchMessage("", 2, []Commit{{Message: "chore: x", Merge: true}, {Message: "Merge all [skip-checks]\n\nx"}}))
	assert.Equal(t, Message{Title: "without a type: no commit (#2)"}, BranchMessage("", 2, nil))
}

func TestActivity_MergeSendsTheMessageOfTheBranch(t *testing.T) {
	w := newWorld(t, taskmodel.StatusInProgress)
	w.gh.repo.commits = []Commit{{Message: "fix(cart): keep items (HERO-9)\n\nWhy: lost.\nExpected: kept."}}
	w.run(t)
	assert.Equal(t, Message{Title: "fix(cart): keep items (HERO-9) (#7)", Body: "Why: lost.\nExpected: kept."}, w.gh.repo.said)
}
