package codelimits

import (
	"strings"
	"testing"
)

// A collection declared away from its literal is still no struct: its Client key is no field,
// and what its method returns counts.
func TestTests_ACollectionDeclaredElsewhere(t *testing.T) {
	t.Parallel()
	const local = "opts.Client().ApplyURI(\"mongodb://localhost:27017\")"
	for name, kind := range map[string]struct{ types, key, other, remote string }{
		"a map":          {"type Factory map[string]*opts.ClientOptions", "\"key\"", "\"other\"", "opts.Client()"},
		"a slice":        {"type Factory []*opts.ClientOptions", "0", "1", "opts.Client()"},
		"an array":       {"type Factory [2]*opts.ClientOptions", "0", "1", "opts.Client()"},
		"a function map": {"type Factory map[string]any", "\"key\"", "\"other\"", "opts.Client"},
	} {
		for where, at := range map[string]struct{ dir, literal, key, alias string }{
			"in another file": {dir: "a", literal: "Factory", key: "Client"},
			"in a package":    {dir: "b", literal: "b.Factory", key: "Client"},
			"behind an alias": {dir: "b", literal: "Local", key: "Client", alias: "type Local = b.Factory\n"},
		} {
			for how, dial := range map[string]string{
				"called": "c, _ := mongo.Connect(LITERAL.Client())",
				"copied": "m := LITERAL.Client; c, _ := mongo.Connect(m())",
			} {
				for what, c := range map[string]struct {
					entries, result string
					counted         bool
				}{
					"a remote method":                 {at.key + ": " + kind.remote, "remote()", false},
					"remote beside a local one":       {at.key + ": remote(), OTHER: " + local, "remote()", false},
					"the local entry":                 {at.key + ": remote(), OTHER: " + local, "f[OTHER]", true},
					"the remote one beside a local":   {at.key + ": remote(), OTHER: " + local, "f[Client]", false},
					"the keyed default":               {at.key + ": opts.Client(), OTHER: remote()", "f[Client]", true},
					"a default beside the remote key": {at.key + ": remote(), OTHER: opts.Client()", "f[OTHER]", true},
				} {
					t.Run(strings.Join([]string{name, where, how, what}, " "), func(t *testing.T) {
						t.Parallel()
						imports := "\t" + mongoImport + "\topts \"" + driverOptions + "\"\n"
						if at.dir == "b" {
							imports += "\t\"" + module + "b\"\n"
						}
						entries := strings.ReplaceAll(c.entries, "OTHER", kind.other)
						returned := strings.ReplaceAll(c.result, "OTHER", kind.other)
						if name == "a function map" && strings.HasPrefix(returned, "f[") {
							returned += ".(*opts.ClientOptions)"
						}
						own := "" // an imported literal keys with a bare constant of its own file
						if at.dir == "b" {
							own = "const Client = " + kind.key + "\n"
						}
						files := map[string]string{
							at.dir + "/types.go": "package " + at.dir + "\n\nimport opts \"" + driverOptions + "\"\n\nconst Client = " + kind.key +
								"\n\n" + kind.types + "\n\nfunc (f Factory) Client() *opts.ClientOptions { return " + returned + " }\n",
							"a/a_test.go": "package a\n\nimport (\n" + imports + ")\n\n" + own + at.alias + "func TestA(t *testing.T) { " +
								strings.Replace(dial, "LITERAL", at.literal+"{"+entries+"}", 1) + "; c.Ping(ctx, nil) }\n",
						}
						var want []string
						if c.counted {
							want = []string{"a/a_test.go has 1"}
						}
						said(t, tests(t, files), want)
					})
				}
			}
		}
	}
}

// The root folder of the module is a package too, and its collection is no struct.
func TestTests_ACollectionOfTheRootPackage(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		entries, result string
		want            []string
	}{
		"a default under the key": {"Client: opts.Client()", "remote()", nil},
		"a local entry returned":  {"Client: remote(), \"local\": " + rootLocal, "f[\"local\"]", []string{"a/a_test.go has 1"}},
	} {
		for how, alias := range map[string]string{"imported": "", "aliased": "b "} {
			t.Run(name+" "+how, func(t *testing.T) {
				t.Parallel()
				files := map[string]string{
					"types.go": "package b\n\nimport opts \"" + driverOptions + "\"\n\nconst Client = \"key\"\n\ntype Factory map[string]*opts.ClientOptions\n\n" +
						"func (f Factory) Client() *opts.ClientOptions { return " + c.result + " }\n",
					"a/a_test.go": "package a\n\nimport (\n\t" + mongoImport + "\topts \"" + driverOptions + "\"\n\t" + alias + "\"" +
						strings.TrimSuffix(module, "/") + "\"\n)\n\nconst Client = \"key\"\n\nfunc TestA(t *testing.T) { c, _ := mongo.Connect(b.Factory{" + c.entries + "}.Client()); c.Ping(ctx, nil) }\n",
				}
				said(t, tests(t, files), c.want)
			})
		}
	}
}

const rootLocal = "opts.Client().ApplyURI(\"mongodb://localhost:27017\")"
