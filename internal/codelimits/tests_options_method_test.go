package codelimits

import (
	"strings"
	"testing"
)

// A Client method is read as it runs: through branches, loops, named results, a pointer to
// its receiver and a conversion of it.
func TestTests_WhatAClientMethodReturns(t *testing.T) {
	t.Parallel()
	const (
		local = "opts.Client().ApplyURI(\"mongodb://localhost:27017\")"
		list  = "type Factory []*opts.ClientOptions\n\nfunc (f Factory) Client() "
		lit   = "Factory{0: remote(), 1: " + local + "}"
		def   = "Factory{0: remote(), 1: opts.Client()}"
		str   = "type Factory string\n\nfunc (f Factory) Client() *opts.ClientOptions { uri := string(f); return opts.Client().ApplyURI(uri) }"
	)
	for name, c := range map[string]struct{ types, setup, of string }{
		"a conditional write": {list + "*opts.ClientOptions { o := remote(); if ok { o = f[1] }; return o }", "", lit},
		"a conditional setup": {list + "*opts.ClientOptions { o := remote(); if ok { o.SetHosts([]string{\"localhost:27017\"}) }; return o }", "", def},
		"a named result":      {list + "(o *opts.ClientOptions) { o = f[1]; return }", "", lit},
		"a default by name":   {list + "(o *opts.ClientOptions) { o = f[1]; return }", "", def},
		"a return in a loop":  {list + "*opts.ClientOptions { for range f { return f[1] }; return remote() }", "", lit},
		"a pointer":           {list + "*opts.ClientOptions { return f[1] }", "v := " + lit + "; p := &v; ", "p"},
		"a dereference":       {list + "*opts.ClientOptions { return f[1] }", "v := " + def + "; p := &v; ", "(*p)"},
		"a conversion":        {str, "", "Factory(\"mongodb://localhost:27017\")"},
	} {
		for how, dial := range map[string]string{
			"called": "c, _ := mongo.Connect(OF.Client())",
			"copied": "m := OF.Client; c, _ := mongo.Connect(m())",
		} {
			t.Run(name+" "+how, func(t *testing.T) {
				t.Parallel()
				src := "package a\n\nimport (\n\t" + mongoImport + "\topts \"" + driverOptions + "\"\n)\n\n" + c.types +
					"\n\nfunc TestA(t *testing.T) { " + c.setup + strings.Replace(dial, "OF", c.of, 1) + "; c.Ping(ctx, nil) }\n"
				said(t, tests(t, map[string]string{"a/a_test.go": src}), []string{"a/a_test.go has 1"})
			})
		}
	}
}

// A return of a func literal inside the method is not a return of the method.
func TestTests_AReturnOfAClosureIsNotTheMethods(t *testing.T) {
	t.Parallel()
	src := "package a\n\nimport (\n\t" + mongoImport + "\topts \"" + driverOptions + "\"\n)\n\n" +
		"type Factory []*opts.ClientOptions\n\nfunc (f Factory) Client() *opts.ClientOptions { _ = func() *opts.ClientOptions { return f[1] }; return remote() }\n\n" +
		"func TestA(t *testing.T) { c, _ := mongo.Connect(Factory{1: opts.Client()}.Client()); c.Ping(ctx, nil) }\n"
	said(t, tests(t, map[string]string{"a/a_test.go": src}), nil)
}
