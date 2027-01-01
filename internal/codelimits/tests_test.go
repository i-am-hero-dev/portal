package codelimits

import (
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	mongoTest = "package a\n\nimport db \"iamhero.dev/pkg/dockertool/dockermongo\"\n\nfunc TestA(t *testing.T) { db.Start(t) }\n"
	helper    = "package a\n\nimport db \"iamhero.dev/pkg/dockertool/dockermongo\"\n\nfunc setup(t *testing.T) *site { return &site{db.OwnDatabase(t)} }\n"
	iface     = "package a\n\nimport \"context\"\n\ntype Storage interface {\n\tReader\n\tSave(ctx context.Context, t *Task) error\n}\n\ntype Reader interface{ Find(ctx context.Context, id string) (*Task, error) }\n\ntype Clock interface{ Now() int }\n\ntype Files interface { Delete(ctx context.Context, id string) error }\n\ntype Task struct{}\n"
	stored    = "package storage\n\nimport (\n\t\"context\"\n\n\t\"iamhero.dev/a\"\n)\n\ntype Mongo struct{}\n\nfunc (m *Mongo) Find(ctx context.Context, id string) (*a.Task, error) { return nil, nil }\nfunc (m *Mongo) Save(context.Context, *a.Task) error { return nil }\nfunc (m *Mongo) Delete(context.Context, string) error { return nil }\n"
	reader    = "func (f *fake) Find(_ context.Context, id string) (*a.Task, error) { return nil, nil }\n"
	head      = "package a_test\n\nimport (\n\t\"context\"\n\n\t\"iamhero.dev/a\"\n)\n\n"
)

// tests puts the files into a repository and returns what Tests says of them.
func tests(t *testing.T, files map[string]string) []string {
	t.Helper()
	root := t.TempDir()
	for rel, text := range files {
		put(t, root, rel, text)
	}
	found, err := Tests(root)
	require.NoError(t, err)
	return found
}

func TestTests_OnAServer(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		files map[string]string
		want  []string
	}{
		"not in the list":            {map[string]string{"a/a_test.go": mongoTest}, []string{"a/a_test.go has 1 tests and helpers on a real server, 0 allowed"}},
		"with a build tag":           {map[string]string{"a/a_test.go": "//go:build integration\n\n" + mongoTest}, []string{"a/a_test.go has 1"}},
		"as the list says":           {map[string]string{"a/a_test.go": mongoTest, serverFile: "a/a_test.go 1\n"}, nil},
		"one more":                   {map[string]string{"a/a_test.go": mongoTest + "\nfunc TestB(t *testing.T) { db.Start(t) }\n", serverFile: "a/a_test.go 1\n"}, []string{"a/a_test.go has 2 tests and helpers on a real server, 1 allowed"}},
		"one less":                   {map[string]string{"a/a_test.go": mongoTest, serverFile: "a/a_test.go 2\n"}, []string{"write 1 for it in " + serverFile}},
		"clean and listed":           {map[string]string{"a/a_test.go": "package a\n", serverFile: "a/a_test.go 2\n"}, []string{"remove it from " + serverFile}},
		"not in this repository":     {map[string]string{serverFile: "a/a_test.go 2\n"}, nil},
		"in a storage package":       {map[string]string{"a/storage/a_test.go": mongoTest}, nil},
		"nearly a storage":           {map[string]string{"a/storages/a_test.go": mongoTest}, []string{"a/storages/a_test.go has 1"}},
		"not a test":                 {map[string]string{"a/a.go": mongoTest}, nil},
		"through a helper":           {map[string]string{"a/help_test.go": helper, serverFile: "a/help_test.go 1\n", "a/a_test.go": "package a\n\nfunc TestA(t *testing.T) { s := setup(t); s.open() }\n"}, []string{"a/a_test.go has 1"}},
		"through two":                {map[string]string{"a/help_test.go": helper + "\nfunc site2(t *testing.T) *site { return setup(t) }\n", serverFile: "a/help_test.go 2\n", "a/a_test.go": "package a\n\nfunc TestA(t *testing.T) { site2(t) }\n"}, []string{"a/a_test.go has 1"}},
		"a variable like it":         {map[string]string{"a/help_test.go": helper, serverFile: "a/help_test.go 1\n", "a/a_test.go": "package a\n\nfunc TestA(t *testing.T) { setup := 1; use(setup) }\n"}, nil},
		"another package's":          {map[string]string{"a/help_test.go": helper, serverFile: "a/help_test.go 1\n", "b/b_test.go": "package b\n\nfunc TestB(t *testing.T) { setup(t) }\n"}, nil},
		"a package of helpers":       {map[string]string{"kit/kit.go": helper, "a/a_test.go": "package a\n\nimport \"iamhero.dev/kit\"\n\nfunc TestA(t *testing.T) { kit.Setup(t) }\n"}, []string{"a/a_test.go has 1"}},
		"dockertest":                 {map[string]string{"a/a_test.go": "package a\n\nimport \"github.com/ory/dockertest/v3\"\n\nfunc TestA(t *testing.T) { dockertest.NewPool(\"\") }\n"}, []string{"a/a_test.go has 1"}},
		"the docker program":         {map[string]string{"a/a_test.go": "package a\n\nimport \"os/exec\"\n\nfunc TestA(t *testing.T) { exec.Command(\"docker\", \"run\", \"mongo\") }\n"}, []string{"a/a_test.go has 1"}},
		"docker run of a helper":     {map[string]string{"a/help.go": "package a\n\nimport \"os/exec\"\n\nfunc start() { exec.Command(\"docker\", \"run\", \"-d\", \"mongo\") }\n", "a/a_test.go": "package a\n\nfunc TestA(t *testing.T) { start() }\n"}, []string{"a/a_test.go has 1"}},
		"docker ps of a helper":      {map[string]string{"a/help.go": "package a\n\nimport \"os/exec\"\n\nfunc list() { exec.Command(\"docker\", \"ps\") }\n", "a/a_test.go": "package a\n\nfunc TestA(t *testing.T) { list() }\n"}, nil},
		"docker run of another kind": {map[string]string{"a/help.go": "package a\n\nimport \"os/exec\"\n\nfunc start() { exec.CommandContext(ctx, \"docker\", \"--context\", \"x\", \"container\", \"run\", \"mongo\") }\n", "a/a_test.go": "package a\n\nfunc TestA(t *testing.T) { start() }\n"}, []string{"a/a_test.go has 1"}},
		"run as a name":              {map[string]string{"a/help.go": "package a\n\nimport \"os/exec\"\n\nfunc look() { exec.Command(\"docker\", \"inspect\", \"run\"); exec.Command(\"echo\", \"docker\", \"run\") }\n", "a/a_test.go": "package a\n\nfunc TestA(t *testing.T) { look() }\n"}, nil},
		"a file called run":          {map[string]string{"a/help.go": "package a\n\nimport \"os/exec\"\n\nfunc help() { exec.Command(\"docker\", \"--tlscacert\", \"run\", \"inspect\", \"mongo\") }\n", "a/a_test.go": "package a\n\nfunc TestA(t *testing.T) { help() }\n"}, nil},
		"run behind TLS files":       {map[string]string{"a/help.go": "package a\n\nimport \"os/exec\"\n\nfunc help() { exec.CommandContext(ctx, \"docker\", \"--tlscacert\", \"ca.pem\", \"--tlscert\", \"c.pem\", \"--tlskey\", \"k.pem\", \"run\", \"mongo\") }\n", "a/a_test.go": "package a\n\nfunc TestA(t *testing.T) { help() }\n"}, []string{"a/a_test.go has 1"}},
		"only a budget of time":      {map[string]string{"a/a_test.go": "package a\n\nimport \"iamhero.dev/pkg/dockertool\"\n\nfunc TestA(t *testing.T) { dockertool.WithinBudget(t) }\n"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			said(t, tests(t, c.files), c.want)
		})
	}
}

func TestTests_Fakes(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		test string
		want []string
	}{
		"a part of the storage":      {head + "type fake struct{}\n\n" + reader, []string{"a/a_test.go has 1 hand-written fakes of a storage, 0 allowed"}},
		"it embeds the interface":    {head + "type fake struct{ a.Storage }\n", []string{"a/a_test.go has 1"}},
		"it embeds another fake":     {head + "type fake struct{}\n\n" + reader + "\ntype slow struct{ *fake }\n", []string{"a/a_test.go has 2"}},
		"inside a function":          {head + "func TestA(t *testing.T) {\n\ttype fake struct{ a.Reader }\n}\n", []string{"a/a_test.go has 1"}},
		"two of one name":            {head + "func TestA(t *testing.T) {\n\ttype fake struct{ a.Reader }\n}\n\nfunc TestB(t *testing.T) {\n\ttype fake struct{ a.Reader }\n}\n", []string{"a/a_test.go has 2"}},
		"an alias of the interface":  {head + "type Store = a.Storage\n\ntype fake struct{ Store }\n", []string{"a/a_test.go has 1"}},
		"through a type of the test": {head + "type inner struct{ a.Storage }\n\ntype outer struct{ inner }\n", []string{"a/a_test.go has 2"}},
		"an alias alone":             {head + "type Store = a.Storage\n", nil},
		"around the real storage":    {head + "import db \"iamhero.dev/a/storage\"\n\ntype fake struct{ *db.Mongo }\n", []string{"a/a_test.go has 1"}},
		"a file store":               {head + "type files struct{}\n\nfunc (files) Delete(context.Context, string) error { return nil }\n", nil},
		"another type in a method":   {head + "type fake struct{}\n\nfunc (f *fake) Find(_ context.Context, id int) (*a.Task, error) { return nil, nil }\n", nil},
		"no interface of storage":    {head + "type clock struct{}\n\nfunc (clock) Now() int { return 1 }\n", nil},
		"a mock":                     {head + "import \"iamhero.dev/a/mocks\"\n\nfunc TestA(t *testing.T) { mocks.NewStorage(t) }\n", nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			said(t, tests(t, map[string]string{"a/a.go": iface, "a/storage/s.go": stored, "a/a_test.go": c.test}), c.want)
		})
	}
	t.Run("another type of that name in the outside tests", func(t *testing.T) {
		t.Parallel()
		inside := "package a\n\nimport \"context\"\n\ntype fake struct{}\n\nfunc (f *fake) Find(_ context.Context, id string) (*Task, error) { return nil, nil }\n"
		said(t, tests(t, map[string]string{"a/a.go": iface, "a/storage/s.go": stored, "a/a_test.go": inside, "a/z_test.go": "package a_test\n\ntype fake struct{}\n", fakeFile: "a/a_test.go 1\n"}), nil)
	})
	t.Run("in the list, and in a storage package", func(t *testing.T) {
		t.Parallel()
		fake := head + "type fake struct{}\n\n" + reader
		said(t, tests(t, map[string]string{"a/a.go": iface, "a/storage/s.go": stored, "a/a_test.go": fake, "a/storage/s_test.go": fake, fakeFile: "a/a_test.go 1\n"}), nil)
	})
}

func said(t *testing.T, found, want []string) {
	t.Helper()
	require.Len(t, found, len(want), "%v", found)
	for i := range want {
		require.Contains(t, found[i], want[i])
	}
}

// A change cannot raise a number together with the code.
func TestChanges_TheListsOfTests(t *testing.T) {
	t.Parallel()
	t.Run("a listed file is gone", func(t *testing.T) {
		t.Parallel()
		root := repo(t, map[string]string{serverFile: "a_test.go 2\n", serverCheck: "package codelimits\n", "a_test.go": "package a\n"})
		run(t, root, "rm", "-q", "a_test.go")
		check(t, root, "a_test.go is gone: remove it from "+serverFile)
	})
	for _, l := range lists[1:] {
		for name, c := range map[string]struct{ text, want string }{
			"a higher number": {"a_test.go 3\nb_test.go 1\n", "a_test.go 3: this list only shrinks"},
			"another file":    {"a_test.go 2\nb_test.go 1\nc_test.go 1\n", "c_test.go 1: this list only shrinks"},
			"lower":           {"a_test.go 1\n", ""},
		} {
			t.Run(l.file+" "+name, func(t *testing.T) {
				t.Parallel()
				root := repo(t, map[string]string{l.file: "a_test.go 2\nb_test.go 1\n", l.check: "package codelimits\n"})
				put(t, root, l.file, c.text)
				check(t, root, c.want)
			})
		}
	}
}
