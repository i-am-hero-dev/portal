package codelimits

import (
	"strings"
	"testing"
)

const selectedLocal = "opts.Client().ApplyURI(\"mongodb://localhost:27017\")"

// dialsOfSelected checks a called and a copied Client method of a collection.
func dialsOfSelected(t *testing.T, types, setup, of string, want []string) {
	for how, dial := range map[string]string{
		"called": "c, _ := mongo.Connect(OF.Client())",
		"copied": "m := OF.Client; c, _ := mongo.Connect(m())",
	} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			src := "package a\n\nimport (\n\t" + mongoImport + "\topts \"" + driverOptions + "\"\n)\n\n" + types +
				"\n\nfunc TestA(t *testing.T) { " + setup + strings.Replace(dial, "OF", of, 1) + "; c.Ping(ctx, nil) }\n"
			said(t, tests(t, map[string]string{"a/a_test.go": src}), want)
		})
	}
}

// The entry that a method selects does not take the local address of the entry beside it.
func TestTests_ASelectedRemoteEntry(t *testing.T) {
	t.Parallel()
	const lit = "Factory{0: remote(), 1: " + selectedLocal + "}"
	for kind, of := range map[string]string{"map": "map[int]", "slice": "[]", "array": "[2]"} {
		for name, body := range map[string]string{
			"a copy":        "g := f; return g[0]",
			"parentheses":   "return (f)[0]",
			"a local index": "i := 0; return f[i]",
		} {
			t.Run(kind+" "+name, func(t *testing.T) {
				t.Parallel()
				types := "type Factory " + of + "*opts.ClientOptions\n\nfunc (f Factory) Client() *opts.ClientOptions { " + body + " }"
				dialsOfSelected(t, types, "", lit, nil)
			})
		}
	}
}

// An entry that may have changed since its literal is read with all that holds it.
func TestTests_AnEntryThatMayHaveChanged(t *testing.T) {
	t.Parallel()
	const lit = "Factory{0: " + selectedLocal + ", 1: remote()}"
	for name, body := range map[string]string{
		"a fill in":          "g := f; if g[0] == nil { g[0] = remote() }; return g[0]",
		"an unknown index":   "g := f; for i := range g { g[i] = f[0] }; return g[1]",
		"a jump":             "g := f; goto d; g[0] = remote(); d: return g[0]",
		"a call":             "g := f; copy(g, f[1:]); return g[0]",
		"shared storage":     "g := f; f[1] = f[0]; return g[1]",
		"a method of a part": "g := f; _ = (g).fill(); return g[1]",
		"a method value":     "g := f; fill := g.fill; _ = fill(); return g[1]",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			types := "type Factory []*opts.ClientOptions\n\nfunc (f Factory) Client() *opts.ClientOptions { " + body + " }"
			dialsOfSelected(t, types, "", lit, []string{"a/a_test.go has 1"})
		})
	}
}

// A caller that may have rearranged the entries leaves them read with all that holds them.
func TestTests_ACollectionTheCallerChanged(t *testing.T) {
	t.Parallel()
	const types = "type Factory []*opts.ClientOptions\n\nfunc (f Factory) Client() *opts.ClientOptions { g := f; return g[0] }"
	const lit = "v := Factory{0: remote(), 1: " + selectedLocal + "}; "
	dialsOfSelected(t, types, lit+"slices.Reverse(v); ", "v", []string{"a/a_test.go has 1"})
	t.Run("unchanged", func(t *testing.T) {
		t.Parallel()
		dialsOfSelected(t, types, lit, "v", nil)
	})
}

// A pointer receiver keeps the entries of what it may point at.
func TestTests_APointerReceiverKeepsItsEntries(t *testing.T) {
	t.Parallel()
	const (
		def    = "Factory{0: remote(), 1: opts.Client()}"
		remote = "Factory{0: remote(), 1: remote()}"
		value  = "type Factory []*opts.ClientOptions\n\nfunc (f Factory) Client() *opts.ClientOptions { return f[1] }"
		star   = "type Factory []*opts.ClientOptions\n\nfunc (f *Factory) Client() *opts.ClientOptions { return (*f)[1] }"
	)
	for name, c := range map[string]struct{ types, setup, of string }{
		"a dereferenced receiver":   {star, "v := " + def + "; p := &v; ", "p"},
		"a literal pointer":         {value, "p := &" + def + "; ", "(*p)"},
		"an address":                {value, "v := " + def + "; ", "(&v)"},
		"a conditional pointer":     {value, "a := " + def + "; b := " + remote + "; p := &a; if ok { p = &b }; ", "p"},
		"a copy of a conditional":   {value, "a := " + def + "; b := " + remote + "; p := &a; if ok { p = &b }; q := p; ", "q"},
		"either of two assignments": {value, "a := " + def + "; b := " + remote + "; var p *Factory; if ok { p = &a } else { p = &b }; ", "(*p)"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dialsOfSelected(t, c.types, c.setup, c.of, []string{"a/a_test.go has 1"})
		})
	}
}
