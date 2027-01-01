package codelimits

import "testing"

// A func field of a literal read in place is still the builder it holds.
func TestTests_TheBuilderInAnInlineClientField(t *testing.T) {
	t.Parallel()
	const inline = "struct{ Client func() *opts.ClientOptions }{Client: opts.Client}.Client"
	for name, body := range map[string]string{
		"called":              "c, _ := mongo.Connect(" + inline + "())",
		"copied, then called": "build := " + inline + "; c, _ := mongo.Connect(build())",
		"through a pointer":   "c, _ := mongo.Connect((&struct{ Client func() *opts.ClientOptions }{Client: opts.Client}).Client())",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			src := "package a\n\nimport (\n\t" + mongoImport + "\topts \"" + driverOptions + "\"\n)\n\n" +
				"func TestA(t *testing.T) { " + body + "; c.Ping(ctx, nil) }\n"
			said(t, tests(t, map[string]string{"a/a_test.go": src}), []string{"a/a_test.go has 1"})
		})
	}
}

// A key of a map, slice or array that reads like the method does not stand in for it.
func TestTests_ACollectionKeyIsNoClientField(t *testing.T) {
	t.Parallel()
	for name, kind := range map[string]struct{ types, literal string }{
		"a map":    {"const Client = \"key\"\n\ntype Factory map[string]*opts.ClientOptions", "Factory{Client: opts.Client()}"},
		"a slice":  {"const Client = 0\n\ntype Factory []*opts.ClientOptions", "Factory{Client: opts.Client()}"},
		"an array": {"const Client = 0\n\ntype Factory [2]*opts.ClientOptions", "&Factory{Client: opts.Client()}"},
	} {
		for how, dial := range map[string]string{
			"called": "c, _ := mongo.Connect((" + kind.literal + ").Client())",
			"copied": "m := (" + kind.literal + ").Client; c, _ := mongo.Connect(m())",
		} {
			t.Run(name+" "+how, func(t *testing.T) {
				t.Parallel()
				src := "package a\n\nimport (\n\t" + mongoImport + "\topts \"" + driverOptions + "\"\n)\n\n" + kind.types +
					"\n\nfunc (Factory) Client() *opts.ClientOptions { return remote() }\n\n" +
					"func TestA(t *testing.T) { " + dial + "; c.Ping(ctx, nil) }\n"
				said(t, tests(t, map[string]string{"a/a_test.go": src}), nil)
			})
		}
	}
	t.Run("a local entry beside the key", func(t *testing.T) {
		t.Parallel()
		src := "package a\n\nimport (\n\t" + mongoImport + "\topts \"" + driverOptions + "\"\n)\n\nconst Client = 0\n\n" +
			"type Hosts []*opts.ClientOptions\n\nfunc (h Hosts) Client() *opts.ClientOptions { return h[1] }\n\n" +
			"func TestA(t *testing.T) { c, _ := mongo.Connect(Hosts{Client: remote(), 1: opts.Client().ApplyURI(\"mongodb://localhost:27017\")}.Client()); c.Ping(ctx, nil) }\n"
		said(t, tests(t, map[string]string{"a/a_test.go": src}), []string{"a/a_test.go has 1"})
	})
}
