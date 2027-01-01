package codelimits

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// A file that moved or was split takes its number along; nothing else gets one.
func TestChanges_AListedFileMoves(t *testing.T) {
	t.Parallel()
	const (
		head  = "package a\n\n"
		testA = "func TestA(t *testing.T) { one(); two(); three() }\n\n"
		testB = "// TestB is the second.\nfunc TestB(t *testing.T) { four(); five(); six() }\n"
		other = "func TestC(t *testing.T) { other() }\n"
		two   = head + testA + testB
		// an ordinary file: its helpers are followed and not counted
		helpers = head + "import db \"iamhero.dev/pkg/dockertool/dockermongo\"\n\n" +
			"func one() { db.Start() }\n\nfunc four() { db.Start() }\n\nfunc other() { db.Start() }\n"
	)
	for name, c := range map[string]struct {
		gone       []string
		files      map[string]string
		list, want string
		counted    bool // the list says what the tree has
	}{
		"renamed":           {[]string{"a/a_test.go"}, map[string]string{"a/new_test.go": two}, "a/new_test.go 2\n", "", true},
		"to another folder": {[]string{"a/a_test.go"}, map[string]string{"c/a_test.go": two}, "c/a_test.go 2\n", "", false},
		"split": {nil, map[string]string{"a/a_test.go": head + testA, "a/new_test.go": head + testB},
			"a/a_test.go 1\na/new_test.go 1\n", "", true},
		"a copy, not a split": {nil, map[string]string{"a/new_test.go": head + testB}, "a/a_test.go 1\na/new_test.go 1\n",
			"a/new_test.go 1: this list only shrinks", false},
		"another one in place of one": {nil, map[string]string{"a/a_test.go": head + testA, "a/new_test.go": head + other},
			"a/a_test.go 1\na/new_test.go 1\n", "a/new_test.go 1: this list only shrinks", true},
		"split, with one more": {nil, map[string]string{"a/a_test.go": head + testA, "a/new_test.go": head + testB + other},
			"a/a_test.go 1\na/new_test.go 2\n", "a/new_test.go 2: this list only shrinks", false},
		"into a file of the past": {nil, map[string]string{"a/a_test.go": head + testA, "a/old_test.go": head + testB},
			"a/a_test.go 1\na/old_test.go 1\n", "a/old_test.go 1: this list only shrinks", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := repo(t, map[string]string{
				"a/a_test.go": two, "a/old_test.go": "package a\n", "a/help.go": helpers,
				serverFile: "a/a_test.go 2\n", serverCheck: "package codelimits\n",
			})
			clean(t, root)
			for _, f := range c.gone {
				run(t, root, "rm", "-q", f)
			}
			for f, text := range c.files {
				put(t, root, f, text)
			}
			put(t, root, serverFile, c.list)
			commit(t, root, "move")
			if c.counted {
				clean(t, root)
			}
			check(t, root, c.want)
		})
	}
}

// clean: the lists say what the tree has, so only the comparison with the base can object.
func clean(t *testing.T, root string) {
	t.Helper()
	found, err := Tests(root)
	require.NoError(t, err)
	require.Empty(t, found)
}

func TestChanges_AStorageFakeMoves(t *testing.T) {
	t.Parallel()
	const fake = head + "type fake struct{}\n\n" + reader
	const slow = head + "type slow struct{}\n\nfunc (slow) Find(_ context.Context, id string) (*a.Task, error) { return nil, nil }\n"
	for name, c := range map[string]struct{ added, want string }{
		"the type moved":       {fake, ""},
		"another in its place": {slow, "a/new_test.go 1: this list only shrinks"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := repo(t, map[string]string{
				"a/a.go": iface, "a/storage/s.go": stored, "a/a_test.go": fake,
				fakeFile: "a/a_test.go 1\n", fakeCheck: "package codelimits\n",
			})
			clean(t, root)
			put(t, root, "a/a_test.go", "package a_test\n")
			put(t, root, "a/new_test.go", c.added)
			put(t, root, fakeFile, "a/new_test.go 1\n")
			commit(t, root, "move")
			clean(t, root)
			check(t, root, c.want)
		})
	}
}

// Only what broke the rule at the base gives its number to a new file.
func TestChanges_ACleanDeclarationGivesNoNumber(t *testing.T) {
	t.Parallel()
	const (
		start = "package a\n\nimport db \"iamhero.dev/pkg/dockertool/dockermongo\"\n\n"
		clean = "func TestB(t *testing.T) { open() }\n"
		old   = "package a\n\nfunc TestA(t *testing.T) { server() }\n\n" + clean
		was   = start + "func server() { db.Start() }\n\nfunc open() {}\n"
		now   = start + "func server() { db.Start() }\n\nfunc open() { db.Start() }\n"
		plain = "type view struct{ n int }\n"
		reads = "\nfunc (view) Find(_ context.Context, id string) (*a.Task, error) { return nil, nil }\n"
	)
	t.Run("a test whose helper got a server", func(t *testing.T) {
		t.Parallel()
		root := repo(t, map[string]string{"a/a_test.go": old, "a/help.go": was, serverFile: "a/a_test.go 1\n", serverCheck: "package codelimits\n"})
		put(t, root, "a/a_test.go", "package a\n")
		put(t, root, "a/new_test.go", "package a\n\n"+clean)
		put(t, root, "a/help.go", now)
		put(t, root, serverFile, "a/new_test.go 1\n")
		commit(t, root, "move")
		check(t, root, "a/new_test.go 1: this list only shrinks")
	})
	t.Run("a type that got the methods of a storage", func(t *testing.T) {
		t.Parallel()
		root := repo(t, map[string]string{
			"a/a.go": iface, "a/storage/s.go": stored, "a/a_test.go": head + "type fake struct{}\n\n" + reader + "\n" + plain,
			fakeFile: "a/a_test.go 1\n", fakeCheck: "package codelimits\n",
		})
		put(t, root, "a/a_test.go", "package a_test\n")
		put(t, root, "a/new_test.go", head+plain+reads)
		put(t, root, fakeFile, "a/new_test.go 1\n")
		commit(t, root, "move")
		check(t, root, "a/new_test.go 1: this list only shrinks")
	})
}

// The change that brings a list may fill it.
func TestChanges_TheListIsNew(t *testing.T) {
	t.Parallel()
	root := repo(t, map[string]string{"a_test.go": "package a\n"})
	put(t, root, serverFile, "a_test.go 2\n")
	put(t, root, serverCheck, "package codelimits\n")
	commit(t, root, "the check")
	found, err := Changes(root, "main")
	require.NoError(t, err)
	require.Empty(t, found)
}
