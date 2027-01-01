package codelimits

import "testing"

// Both names of the same options must see a host written through either of them.
func TestTests_OptionsUnderTwoNames(t *testing.T) {
	t.Parallel()
	const head = "package a\n\nimport (\n\t\"go.mongodb.org/mongo-driver/v2/mongo\"\n" +
		"\t\"go.mongodb.org/mongo-driver/v2/mongo/options\"\n)\n\nfunc TestA(t *testing.T) { "
	const field = "s := struct{ O *options.ClientOptions }{options.Client()}; o := s.O; "
	const taken = "v := options.ClientOptions{}; "
	for name, c := range map[string]struct{ setup, dialled string }{
		"a field copied before the write":    {field + "s.O.Hosts = h", "o"},
		"a copy of a field written":          {field + "o.Hosts = h", "s.O"},
		"a variable written after its &":     {taken + "o := &v; v.Hosts = h", "o"},
		"a variable written through its &":   {taken + "o := &v; o.Hosts = h", "&v"},
		"a variable written before its &":    {taken + "v.Hosts = h; o := &v", "o"},
		"two pointers to one variable":       {taken + "o, p := &v, &v; p.Hosts = h", "o"},
		"a pointer given an address by call": {taken + "o := &v; o.SetHosts(h)", "&v"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for host, want := range map[string][]string{
				"db.example:27017": nil,
				"localhost:27017":  {"a/a_test.go has 1"},
			} {
				src := head + "h := []string{\"" + host + "\"}; " + c.setup +
					"; c, _ := mongo.Connect(" + c.dialled + "); c.Ping(ctx, nil) }\n"
				said(t, tests(t, map[string]string{"a/a_test.go": src}), want)
			}
		})
	}
}

// A copy of a value is other options; a value that is replaced is still the same variable.
func TestTests_OptionsCopiedAndReplaced(t *testing.T) {
	t.Parallel()
	const head = "package a\n\nimport (\n\t\"go.mongodb.org/mongo-driver/v2/mongo\"\n" +
		"\t\"go.mongodb.org/mongo-driver/v2/mongo/options\"\n)\n\nfunc TestA(t *testing.T) { "
	const taken = "v := options.ClientOptions{}; o := &v; "
	const local, remote = "localhost:27017", "db.example:27017"
	for name, c := range map[string]struct{ setup, dialled string }{
		"replaced by a literal":            {taken + "v = options.ClientOptions{Hosts: h}", "o"},
		"replaced, then written":           {taken + "v = options.ClientOptions{}; v.Hosts = h", "o"},
		"replaced through the pointer":     {taken + "*o = options.ClientOptions{Hosts: h}", "&v"},
		"replaced through a built pointer": {"a := options.Client(); b := a; *a = options.ClientOptions{Hosts: h}", "b"},
		"replaced in a branch":             {"v := options.ClientOptions{Hosts: h}; o := &v; if x { v = options.ClientOptions{Hosts: h} }", "o"},
		"the copy is written":              {"v := options.ClientOptions{Hosts: h}; o := &v; w := v; w.Hosts = g", "o"},
		"the copied one is written":        {"v := options.ClientOptions{Hosts: h}; w := v; o := &v; o.Hosts = g", "&w"},
		"a copy of what has no pointer":    {"v := options.ClientOptions{Hosts: g}; o := &v; w := v; w.Hosts = h", "&w"},
		"a dereference is a copy":          {"a := &options.ClientOptions{Hosts: h}; b := *a; b.Hosts = g", "a"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, hosts := range [][2]string{{local, remote}, {remote, local}} {
				src := head + "h, g := []string{\"" + hosts[0] + "\"}, []string{\"" + hosts[1] + "\"}; " + c.setup +
					"; c, _ := mongo.Connect(" + c.dialled + "); c.Ping(ctx, nil) }\n"
				var want []string
				if hosts[0] == local {
					want = []string{"a/a_test.go has 1"}
				}
				said(t, tests(t, map[string]string{"a/a_test.go": src}), want)
			}
		})
	}
}

// A pointer inside options is not the options: what is shared through it changes no address.
func TestTests_RedisOptionsWithAPointerInside(t *testing.T) {
	t.Parallel()
	const head = "package a\n\nimport \"github.com/redis/go-redis/v9\"\n\nfunc TestA(t *testing.T) { d := tls.Config{}; "
	const local, remote = "localhost:6379", "db.example:6379"
	const two = "a := &redis.Options{Addr: h, TLSConfig: &d}; b := &redis.Options{TLSConfig: &d}; b.Addr = g"
	for name, c := range map[string]struct{ setup, dialled string }{
		"two options share it":          {two, "a"},
		"it is replaced afterwards":     {"o := &redis.Options{Addr: h, TLSConfig: &d}; d = tls.Config{}", "o"},
		"the variable is written":       {"v := redis.Options{Addr: g, TLSConfig: &d}; o := &v; v.Addr = h", "o"},
		"the copy is written":           {"v := redis.Options{Addr: h, TLSConfig: &d}; w := v; w.Addr = g", "&v"},
		"the copy of a literal pointer": {"v := redis.Options{Addr: h, TLSConfig: &tls.Config{}}; w := v; w.Addr = g", "&v"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, hosts := range [][2]string{{local, remote}, {remote, local}} {
				src := head + "h, g := \"" + hosts[0] + "\", \"" + hosts[1] + "\"; " + c.setup + "; redis.NewClient(" + c.dialled + ").Ping(ctx) }\n"
				var want []string
				if hosts[0] == local {
					want = []string{"a/a_test.go has 1"}
				}
				said(t, tests(t, map[string]string{"a/a_test.go": src}), want)
			}
		})
	}
}

func TestTests_RedisOptionsCopied(t *testing.T) {
	t.Parallel()
	const head = "package a\n\nimport \"github.com/redis/go-redis/v9\"\n\nfunc TestA(t *testing.T) { "
	const local, remote = "localhost:6379", "db.example:6379"
	for _, hosts := range [][2]string{{local, remote}, {remote, local}} {
		src := head + "v := redis.Options{Addr: \"" + hosts[0] + "\"}; o := &v; w := v; w.Addr = \"" + hosts[1] + "\"; " +
			"redis.NewClient(o).Ping(ctx) }\n"
		var want []string
		if hosts[0] == local {
			want = []string{"a/a_test.go has 1"}
		}
		said(t, tests(t, map[string]string{"a/a_test.go": src}), want)
	}
}
