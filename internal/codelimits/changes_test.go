package codelimits

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// repo makes a git repository whose branch main holds the files.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	run(t, root, "init", "-q", "-b", "main")
	run(t, root, "config", "user.name", "Alice")
	run(t, root, "config", "user.email", "alice@example.com")
	run(t, root, "config", "commit.gpgsign", "false")
	run(t, root, "config", "core.hooksPath", "/dev/null")
	files["README.md"] = "acme\n"
	for rel, text := range files {
		put(t, root, rel, text)
	}
	commit(t, root, "start")
	run(t, root, "switch", "-qc", "work")
	return root
}

func run(t *testing.T, root string, args ...string) {
	t.Helper()
	_, err := git(root, args...)
	require.NoError(t, err)
}

func commit(t *testing.T, root, message string) {
	t.Helper()
	run(t, root, "add", "-A")
	run(t, root, "commit", "-q", "--allow-empty", "-m", message)
}

// check runs Changes against main and wants one finding with the text, or none.
func check(t *testing.T, root, want string) {
	t.Helper()
	found, err := Changes(root, "main")
	require.NoError(t, err)
	if want == "" {
		require.Empty(t, found)
		return
	}
	require.Len(t, found, 1)
	require.Contains(t, found[0], want)
}

func TestChanges_TaskKeys(t *testing.T) {
	const old = "package a\n\n// Old is from ABC-1.\nvar Old = 1\n"
	for name, c := range map[string]struct{ file, text, want string }{
		"go":                      {"a.go", "package a\n\n// X is for ABC-12.\n", "a.go:3: the comment names the task ABC-12"},
		"a go test":               {"a_test.go", "package a\n\nvar x = 1 // see ABC-12\n", "a_test.go:3:"},
		"the second line of many": {"a.go", "package a\n\n/* one\n   ABC-12 */\n", "a.go:4:"},
		"a go text":               {"a.go", "package a\n\nvar x = \"// ABC-12\"\n", ""},
		"a go raw text":           {"a.go", "package a\n\nvar x = `\n// ABC-12\n`\n", ""},
		"templ":                   {"a.templ", "package a\n\ntempl A() {\n\t<!-- ABC-12 -->\n}\n", "a.templ:4:"},
		"templ go comment":        {"a.templ", "package a\n\n// A is ABC-12.\n", "a.templ:3:"},
		"js":                      {"a.js", "const a = 1; // ABC-12\n", "a.js:1:"},
		"js address":              {"a.js", "const a = \"https://acme.test/t/ABC-12\";\n", ""},
		"js text":                 {"a.js", "const a = \"x // ABC-12\", b = '/* ABC-12', c = `\n// ABC-12`;\n", ""},
		"js after a text":         {"a.js", "const a = \" /*\"; b = \"x\"// ABC-12\n", "a.js:1:"},
		"js after a bracket":      {"a.js", "a = [1]//ABC-12\n", "a.js:1:"},
		"templ with apostrophes":  {"a.templ", "package a\n\n// it's of\n// ABC-12, isn't it\n", "a.templ:4:"},
		"templ attribute":         {"a.templ", "package a\n\ntempl A() {\n\t<a href=\"//acme.test/ABC-12\">x</a>\n}\n", ""},
		"css":                     {"a.css", "a {}\n/* one\n ABC-12\n*/\n", "a.css:3:"},
		"made up":                 {"a.go", "package a\n\n// DEMO-1, HTTP-01 and SHA-256.\n", ""},
		"small letters":           {"a.go", "package a\n\n// utf-8, gpt-5 and abc-12.\n", ""},
		"made up and real":        {"a.go", "package a\n\n// DEMO-1 and ABC-12.\n", "ABC-12"},
		"another kind of file":    {"a.md", "// ABC-12\n", ""},
		"made by templ":           {"a_templ.go", "package a\n\n// ABC-12\n", ""},
		"beside an old one":       {"old.go", old + "\nvar New = 2\n", ""},
		"a second copy":           {"old.go", old + "\n// Old is from ABC-1.\n", "old.go:6:"},
		"code beside an old one":  {"side.go", "package a\n\nvar longer = 1 // ABC-1\n", ""},
		"the documented one":      {"a.go", "package a\n\n// see PROJ-319\n", "a.go:3: the comment names the task PROJ-319"},
		"an old one, shorter":     {"old.go", strings.Replace(old, "// Old is from ABC-1.", "// from ABC-1.", 1), "old.go:3:"},
		"a text made a comment":   {"text.go", "package a\n\n// ABC-1\n", "text.go:3:"},
		"an old one, changed":     {"old.go", strings.Replace(old, "is from", "was for", 1), "old.go:3:"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := repo(t, map[string]string{"old.go": old, "side.go": "package a\n\nvar x = 1 // ABC-1\n", "text.go": "package a\n\nvar s = \"// ABC-1\"\n"})
			put(t, root, c.file, c.text)
			check(t, root, c.want) // git does not know the file yet, or it is not committed
			commit(t, root, "work")
			check(t, root, c.want)
		})
	}
}

func TestChanges_AMovedCommentIsAnOldOne(t *testing.T) {
	root := repo(t, map[string]string{"a.go": "package a\n\n// Old is from ABC-1.\nvar Old = 1\n"})
	run(t, root, "mv", "a.go", "b.go")
	check(t, root, "")
	put(t, root, "c.go", "package a\n\n\t// Old is from ABC-1.\n")
	check(t, root, "c.go:3:")
}

// The line itself did not change, but now it is a comment.
func TestChanges_ALineThatBecameAComment(t *testing.T) {
	root := repo(t, map[string]string{"a.go": "package a\n\nvar s = `\n// ABC-1\n`\n"})
	put(t, root, "a.go", "package a\n\n// ABC-1\n")
	check(t, root, "a.go:3:")
}

// The same words of a file whose comments are not checked are no old comment.
func TestChanges_FromAnotherKindOfFile(t *testing.T) {
	root := repo(t, map[string]string{"a.md": "// ABC-1\n", "a.go": "package a\n"})
	put(t, root, "a.md", "\n")
	put(t, root, "a.go", "package a\n\n// ABC-1\n")
	check(t, root, "a.go:3:")
}

// What came to main after the branch left is not of the branch.
func TestChanges_MainWentOn(t *testing.T) {
	root := repo(t, map[string]string{"a.go": "package a\n"})
	run(t, root, "switch", "-q", "main")
	put(t, root, "b.go", "package a\n\n// ABC-12\n")
	commit(t, root, "other")
	run(t, root, "switch", "-q", "work")
	put(t, root, "c.go", "package a\n")
	commit(t, root, "work")
	check(t, root, "")
}

// A hook of git names the repository it runs for.
func TestChanges_InAHook(t *testing.T) {
	root := repo(t, map[string]string{})
	t.Setenv("GIT_DIR", filepath.Join(t.TempDir(), "other"))
	t.Setenv("GIT_INDEX_FILE", filepath.Join(t.TempDir(), "index"))
	put(t, root, "a.go", "package a\n\n// ABC-12\n")
	commit(t, root, "work")
	check(t, root, "a.go:3:")
}

func TestChanges_NoBase(t *testing.T) {
	_, err := Changes(repo(t, map[string]string{}), "origin/main")
	require.ErrorIs(t, err, ErrNoBase)

	root := repo(t, map[string]string{})
	run(t, root, "checkout", "-q", "--orphan", "apart")
	commit(t, root, "apart")
	_, err = Changes(root, "main")
	require.ErrorIs(t, err, ErrNoBase, "as in a clone that is too short")

	_, err = Changes(t.TempDir(), "main")
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrNoBase, "git failed: that says nothing about the base")
}

// Exit code 1 is the answer no only when git says nothing beside it.
func TestChanges_GitFails(t *testing.T) {
	program, err := exec.LookPath("git")
	require.NoError(t, err)
	for _, c := range [][3]string{
		{"rev-parse", ">&2", "error: bad object"}, {"rev-parse", "", "error: bad object"}, {"rev-parse", ">&2", " "}, {"rev-parse", "", ""},
		{"merge-base", ">&2", "error: bad object"}, {"merge-base", "", "error: bad object"}, {"merge-base", ">&2", " "}, {"merge-base", "", ""},
	} {
		command, stream, says := c[0], c[1], c[2]
		root := repo(t, map[string]string{})
		bin := t.TempDir()
		put(t, bin, "git", "#!/bin/sh\nif [ \"$1\" = "+command+" ]; then echo '"+says+"' "+stream+"; exit 1; fi\nexec '"+program+"' \"$@\"\n")
		require.NoError(t, os.Chmod(filepath.Join(bin, "git"), 0o700)) //nolint:gosec // a program
		t.Setenv("PATH", bin)
		_, err = Changes(root, "main")
		require.ErrorContains(t, err, "git "+command+": exit status 1: "+strings.TrimSpace(says))
		require.NotErrorIs(t, err, ErrNoBase, command)
		t.Setenv("PATH", filepath.Dir(program))
	}
}

// Git writes such a name in quotes, and its extension says whether the file has comments.
func TestChanges_AnUnusualFileName(t *testing.T) {
	for _, name := range []string{`say "hi".js`, "with space.js", "tab\t.js", "line\nbreak.js", `back\slash.js`, "каса.js", "bell\a\x01.js", "a b/a.js b/a.js"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := repo(t, map[string]string{name: "let a\n"})
			put(t, root, name, "let a // see HERO"+"-12\n")
			d, err := readDiff(root, "main")
			require.NoError(t, err)
			require.NotNil(t, d.file(name))
			check(t, root, "HERO"+"-12")
		})
	}
}

func TestChanges_TheListOnlyShrinks(t *testing.T) {
	const list = "# why\na.go 300\nb.go 290\n"
	for name, c := range map[string]struct{ text, want string }{
		"one less":   {"# why\nb.go 290\n", ""},
		"shorter":    {"a.go 299\nb.go 290\n", ""},
		"one more":   {list + "c.go 256\n", "c.go 256: this list only shrinks"},
		"longer":     {"a.go 301\nb.go 290\n", "a.go 301: this list only shrinks"},
		"a new name": {"b.go 290\nc.go 300\n", "c.go 300: this list only shrinks"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := repo(t, map[string]string{longFile: list})
			put(t, root, longFile, c.text)
			check(t, root, c.want)
		})
	}
	t.Run("all gone", func(t *testing.T) {
		root := repo(t, map[string]string{longFile: list})
		require.NoError(t, os.Remove(filepath.Join(root, filepath.FromSlash(longFile))))
		check(t, root, longFile+" is gone")
	})
	t.Run("a new one after the old one was deleted", func(t *testing.T) {
		root := repo(t, map[string]string{lists[0].check: "package codelimits\n"})
		put(t, root, longFile, "a_test.go 300\n")
		check(t, root, "a_test.go 300: this list only shrinks")
	})
	t.Run("the change that brings it", func(t *testing.T) {
		root := repo(t, map[string]string{})
		put(t, root, longFile, list)
		check(t, root, "")
	})
}
