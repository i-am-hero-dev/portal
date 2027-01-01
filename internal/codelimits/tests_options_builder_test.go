package codelimits

import "testing"

const (
	mongoImport   = "\"go.mongodb.org/mongo-driver/v2/mongo\"\n"
	driverOptions = "go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Only the builder of the driver makes default options: other ones may point anywhere.
func TestTests_FactoriesThatOnlyLookLikeTheMongoBuilder(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ options, setup string }{
		"a variable shadows the alias":  {driverOptions, "opts := remote{}; "},
		"a package with a similar path": {"go.mongodb.org/other/mongo/options", ""},
	} {
		for way, connect := range map[string]string{
			"in place":       "c, _ := mongo.Connect(opts.Client())",
			"copied":         "a := opts.Client(); b := a; c, _ := mongo.Connect(b)",
			"in parentheses": "c, _ := mongo.Connect((opts.Client)())",
			"a method value": "build := opts.Client; c, _ := mongo.Connect(build())",
		} {
			t.Run(name+", "+way, func(t *testing.T) {
				t.Parallel()
				src := "package a\n\nimport (\n\t" + mongoImport + "\topts \"" + c.options + "\"\n)\n\n" +
					"func TestA(t *testing.T) { " + c.setup + connect + "; c.Ping(ctx, nil) }\n"
				said(t, tests(t, map[string]string{"a/a_test.go": src}), nil)
			})
		}
	}
}

// However the builder is called, its options name no host: the default server.
func TestTests_EveryWayToCallTheMongoBuilder(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ as, setup, options string }{
		"dot import":      {". ", "", "Client()"},
		"dot, held":       {". ", "build := Client; ", "build()"},
		"in parentheses":  {"opts ", "", "(opts.Client)()"},
		"a local name":    {"opts ", "build := opts.Client; ", "build()"},
		"a second name":   {"opts ", "a := opts.Client; var b = a; ", "(b)()"},
		"the v1 location": {"opts ", "", "opts.Client()"},
		"two dot imports": {". ", "", "Client()"},
		"held in a field": {"opts ", "var s struct{ b func() any }; s.b = opts.Client; ", "s.b()"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			at := driverOptions
			if name == "the v1 location" {
				at = "go.mongodb.org/mongo-driver/mongo/options"
			}
			after := "\n"
			if name == "two dot imports" {
				after = "\n\t. \"github.com/stretchr/testify/assert\"\n"
			}
			src := "package a\n\nimport (\n\t" + mongoImport + "\t" + c.as + "\"" + at + "\"" + after + ")\n\n" +
				"func TestA(t *testing.T) { " + c.setup + "c, _ := mongo.Connect(" + c.options + "); c.Ping(ctx, nil) }\n"
			said(t, tests(t, map[string]string{"a/a_test.go": src}), []string{"a/a_test.go has 1"})
		})
	}
}

// A factory of its own named Client still hands on the local address it was given.
func TestTests_AClientMethodKeepsALocalAddress(t *testing.T) {
	t.Parallel()
	for name, setup := range map[string]string{
		"held":     "s := settings{\"mongodb://localhost:27017\"}; c, _ := mongo.Connect(s.Client())",
		"in place": "c, _ := mongo.Connect(config(\"mongodb://localhost:27017\").Client())",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			src := "package a\n\nimport (\n\t" + mongoImport + ")\n\nfunc TestA(t *testing.T) { " + setup + "; c.Ping(ctx, nil) }\n"
			said(t, tests(t, map[string]string{"a/a_test.go": src}), []string{"a/a_test.go has 1"})
		})
	}
}
