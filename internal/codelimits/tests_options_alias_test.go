package codelimits

import "testing"

// The builder is known by its import path, not by the name a file gives the package.
func TestTests_MongoOptionsUnderAnAlias(t *testing.T) {
	t.Parallel()
	const head = "package a\n\nimport (\n\t\"go.mongodb.org/mongo-driver/v2/mongo\"\n" +
		"\topts \"go.mongodb.org/mongo-driver/v2/mongo/options\"\n)\n\nfunc TestA(t *testing.T) { "
	counted := []string{"a/a_test.go has 1"}
	for name, c := range map[string]struct {
		setup string
		want  []string
	}{
		"written in place":   {"c, _ := mongo.Connect(opts.Client())", counted},
		"held in a variable": {"a := opts.Client(); b := a; c, _ := mongo.Connect(b)", counted},
		"written under a second name": {"a := opts.Client(); b := a; b.Hosts = []string{\"db.example:27017\"}; " +
			"c, _ := mongo.Connect(a)", nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			said(t, tests(t, map[string]string{"a/a_test.go": head + c.setup + "; c.Ping(ctx, nil) }\n"}), c.want)
		})
	}
}

// Another package of the same name makes no options of the driver.
func TestTests_OtherOptionsPackageIsNotTheDriver(t *testing.T) {
	t.Parallel()
	const src = "package a\n\nimport (\n\t\"go.mongodb.org/mongo-driver/v2/mongo\"\n\t\"example.com/x/options\"\n)\n\n" +
		"func TestA(t *testing.T) { c, _ := mongo.Connect(options.Client()); c.Ping(ctx, nil) }\n"
	said(t, tests(t, map[string]string{"a/a_test.go": src}), nil)
}

// A copy of the value is other options: its address says nothing of the first ones.
func TestTests_ACopyOfDefaultOptionsIsIndependent(t *testing.T) {
	t.Parallel()
	const head = "package a\n\nimport \"github.com/redis/go-redis/v9\"\n\nfunc TestA(t *testing.T) { "
	const copied = "a := &redis.Options{}; b := *a; b.Addr = \"db.example:6379\"; "
	for name, c := range map[string]struct {
		setup, dialled string
		want           []string
	}{
		"the first is dialled": {copied, "a", []string{"a/a_test.go has 1"}},
		"the copy is dialled":  {copied, "&b", nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			src := head + c.setup + "redis.NewClient(" + c.dialled + ").Ping(ctx) }\n"
			said(t, tests(t, map[string]string{"a/a_test.go": src}), c.want)
		})
	}
}
