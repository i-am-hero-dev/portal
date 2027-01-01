package codelimits

import "testing"

// The newest address of options decides where the client of a test goes.
func TestTests_AnAddressSetAgain(t *testing.T) {
	t.Parallel()
	const (
		local  = `[]string{"localhost:27017"}`
		remote = `[]string{"db.example:27017"}`
	)
	code := func(body string) map[string]string {
		return map[string]string{"a/a_test.go": "package a\n\nimport (\n\t\"go.mongodb.org/mongo-driver/v2/mongo\"\n\t\"go.mongodb.org/mongo-driver/v2/mongo/options\"\n)\n\nfunc TestA(t *testing.T) { " + body + "; c.Ping(ctx, nil) }\n"}
	}
	const one = "o := options.Client().SetHosts(" + local + "); "
	for name, c := range map[string]struct {
		body string
		want []string
	}{
		"local, then another":   {one + "o.SetHosts(" + remote + "); c, _ := mongo.Connect(o)", nil},
		"another, then local":   {"o := options.Client().SetHosts(" + remote + "); o.SetHosts(" + local + "); c, _ := mongo.Connect(o)", []string{"a/a_test.go has 1"}},
		"local, then a URI":     {one + `o.ApplyURI("mongodb://db.example"); c, _ := mongo.Connect(o)`, nil},
		"then an unknown URI":   {one + "o.ApplyURI(uri); c, _ := mongo.Connect(o)", []string{"a/a_test.go has 1"}},
		"replaced by an alias":  {one + "p := o; p.SetHosts(" + remote + "); c, _ := mongo.Connect(o)", nil},
		"replaced in a field":   {one + "s := struct{ O *options.ClientOptions }{o}; s.O.SetHosts(" + remote + "); c, _ := mongo.Connect(s.O)", nil},
		"replaced in a branch":  {one + "if ci { o.SetHosts(" + remote + ") }; c, _ := mongo.Connect(o)", []string{"a/a_test.go has 1"}},
		"local given in branch": {"o := options.Client().SetHosts(" + remote + "); if ci { o.SetHosts(" + local + ") }; c, _ := mongo.Connect(o)", []string{"a/a_test.go has 1"}},
		// A function that does not run as it reads keeps what was local.
		"alias under a condition": {one + "p := options.Client().SetHosts(" + remote + "); if ci { p = o }; p.SetHosts(" + remote + "); c, _ := mongo.Connect(o)", []string{"a/a_test.go has 1"}},
		"in an uncalled closure":  {one + "_ = func() { o.SetHosts(" + remote + ") }; c, _ := mongo.Connect(o)", []string{"a/a_test.go has 1"}},
		"deferred":                {one + "defer o.SetHosts(" + remote + "); c, _ := mongo.Connect(o)", []string{"a/a_test.go has 1"}},
		"in a loop post":          {one + "var c *mongo.Client; for ; ci; o.SetHosts(" + remote + ") { c, _ = mongo.Connect(o) }", []string{"a/a_test.go has 1"}},
		"in a deferred closure":   {one + "defer func() { o.SetHosts(" + remote + ") }(); c, _ := mongo.Connect(o)", []string{"a/a_test.go has 1"}},
		"after zero iterations":   {one + "for ci { o.SetHosts(" + remote + ") }; c, _ := mongo.Connect(o)", []string{"a/a_test.go has 1"}},
		"from a ranged address":   {one + "var c *mongo.Client; for _, h := range [][]string{" + local + "} { o.SetHosts(h); c, _ = mongo.Connect(o) }", []string{"a/a_test.go has 1"}},
		"after a break":           {one + "for { if ci { break }; o.SetHosts(" + remote + "); break }; c, _ := mongo.Connect(o)", []string{"a/a_test.go has 1"}},
		"jumped over":             {one + "goto dial; o.SetHosts(" + remote + "); dial: c, _ := mongo.Connect(o)", []string{"a/a_test.go has 1"}},
		// A replacement that surely runs before the dial counts, whatever else the function does.
		"then an error check":   {one + "o.SetHosts(" + remote + "); c, err := mongo.Connect(o); if err != nil { t.Fatal(err) }", nil},
		"then a deferred URI":   {one + "o.SetHosts(" + remote + "); c, _ := mongo.Connect(o); defer other.ApplyURI(uri)", nil},
		"alias and another if":  {one + "p := o; if ci { log() }; p.SetHosts(" + remote + "); c, _ := mongo.Connect(o)", nil},
		"both in one branch":    {one + "var c *mongo.Client; if ci { o.SetHosts(" + remote + "); c, _ = mongo.Connect(o) }", nil},
		"and back, then an if":  {one + "o.SetHosts(" + remote + "); o.SetHosts(" + local + "); o.SetHosts(" + remote + "); if ci { log() }; c, _ := mongo.Connect(o)", nil},
		"on an always remote p": {one + "p := options.Client().SetHosts(" + remote + "); if ci { p = o }; p.SetHosts(" + remote + "); c, _ := mongo.Connect(p)", nil},
		"o set beside a maybe":  {"p := options.Client().SetHosts(" + local + "); o := options.Client(); if ci { p = o }; o.SetHosts(" + remote + "); c, _ := mongo.Connect(p)", []string{"a/a_test.go has 1"}},
		// What a variable holds at the dial is not known, so it replaces nothing.
		"late captured host":  {one + "h := []string{" + `"db.example"` + "}; var c *mongo.Client; f := func() { o.SetHosts(h); c, _ = mongo.Connect(o) }; h = " + local + "; f()", []string{"a/a_test.go has 1"}},
		"host of a loop":      {one + "h := " + remote + "; var c *mongo.Client; for range 2 { o.SetHosts(h); c, _ = mongo.Connect(o); h = " + local + " }", []string{"a/a_test.go has 1"}},
		"closure argument":    {one + "var c *mongo.Client; func(h []string) { o.SetHosts(h); c, _ = mongo.Connect(o) }(" + local + ")", []string{"a/a_test.go has 1"}},
		"empty range hosts":   {"h := " + local + "; for _, h = range [][]string{} {}; o := options.Client().SetHosts(h); c, _ := mongo.Connect(o)", []string{"a/a_test.go has 1"}},
		"empty range options": {one + "for _, o = range []*options.ClientOptions{} {}; c, _ := mongo.Connect(o)", []string{"a/a_test.go has 1"}},
		"copy in a branch":    {one + "s := struct{ O *options.ClientOptions }{options.Client().SetHosts(" + remote + ")}; if ci { s = struct{ O *options.ClientOptions }{o} }; s.O.SetHosts(" + remote + "); c, _ := mongo.Connect(o)", []string{"a/a_test.go has 1"}},
		"range over itself":   {one + "p := o; var c *mongo.Client; for _, p = range []*options.ClientOptions{o} { p.SetHosts(" + remote + "); c, _ = mongo.Connect(o) }", nil},
		// Keys, values and clients of a range are bound apart.
		"a local host from a key":   {"o := options.Client(); var c *mongo.Client; for h := range map[string]bool{`localhost:27017`: true} { o.SetHosts([]string{h}); c, _ = mongo.Connect(o) }", []string{"a/a_test.go has 1"}},
		"a remote host from a key":  {"o := options.Client(); var c *mongo.Client; for h := range map[string]string{`db.example`: `localhost:27017`} { o.SetHosts([]string{h}); c, _ = mongo.Connect(o) }", nil},
		"a local element on remote": {"o := options.Client().SetHosts(" + remote + "); var c *mongo.Client; for _, h := range []string{`localhost:27017`} { o.SetHosts([]string{h}); c, _ = mongo.Connect(o) }", []string{"a/a_test.go has 1"}},
		"ranged into an alias":      {one + "p := options.Client(); for _, p = range []*options.ClientOptions{o} {}; c, _ := mongo.Connect(p)", []string{"a/a_test.go has 1"}},
		"rebound, then set local":   {"o := options.Client(); p := options.Client(); for _, p = range []*options.ClientOptions{o} {}; p.SetHosts(" + local + "); c, _ := mongo.Connect(o)", []string{"a/a_test.go has 1"}},
		"a ranged client":           {one + "d, _ := mongo.Connect(o); var c *mongo.Client; for _, c = range []*mongo.Client{d} {}", []string{"a/a_test.go has 1"}},
		"a default client ranged":   {one + "c, _ := mongo.Connect(); for _, c = range []*mongo.Client{nil} {}", nil},
		"empty range client":        {"c, _ := mongo.Connect(); for _, c = range []*mongo.Client{} {}", []string{"a/a_test.go has 1"}},
		"alias set after its range": {"o := options.Client().SetHosts(" + remote + "); p := o; for _, p = range []*options.ClientOptions{o} {}; p.SetHosts(" + local + "); c, _ := mongo.Connect(o)", []string{"a/a_test.go has 1"}},
		"host of a post closure":    {one + "h := " + remote + "; var c *mongo.Client; for ; ci; func() { o.SetHosts(h); c, _ = mongo.Connect(o) }() { h = " + local + " }", []string{"a/a_test.go has 1"}},
		"an element written later":  {one + "h := []string{`db.example`}; h[0] = `localhost:27017`; o.SetHosts(h); c, _ := mongo.Connect(o)", []string{"a/a_test.go has 1"}},
		"a URI that is added to":    {one + "u := `mongodb://localhost:27017`; u += `/test`; o.ApplyURI(u); c, _ := mongo.Connect(o)", []string{"a/a_test.go has 1"}},
		"left by a label":           {one + "h := `localhost:27017`; L: { if ci { break L }; h = `db.example` }; o.SetHosts([]string{h}); c, _ := mongo.Connect(o)", []string{"a/a_test.go has 1"}},
		"a counter set back":        {"h := `db.example`; o := options.Client(); var c *mongo.Client; for i := 0; i < 1; i, h = i+1, `localhost:27017` { if h == `db.example` { i-- }; o.SetHosts([]string{h}); c, _ = mongo.Connect(o) }", []string{"a/a_test.go has 1"}},
		"a counter written by &":    {"h := `db.example`; o := options.Client(); var c *mongo.Client; for i := 0; i < 1; i, h = i+1, `localhost:27017` { reset(&i); o.SetHosts([]string{h}); c, _ = mongo.Connect(o) }", []string{"a/a_test.go has 1"}},
		"a post that adds nothing":  {"h := `db.example`; o := options.Client(); var c *mongo.Client; for i := 0; i < 1; h = `localhost:27017` { o.SetHosts([]string{h}); c, _ = mongo.Connect(o) }", []string{"a/a_test.go has 1"}},
		"a post by i++":             {"h := `localhost:27017`; o := options.Client(); var c *mongo.Client; for i := 0; i < 1; i++ { o.SetHosts([]string{h}); c, _ = mongo.Connect(o) }", []string{"a/a_test.go has 1"}},
		// What the text order does tell replaces the address.
		"a remote variable":        {one + "h := `db.example`; o.SetHosts([]string{h}); c, _ := mongo.Connect(o)", nil},
		"a remote URI variable":    {one + "u := `mongodb://db.example`; o.ApplyURI(u); c, _ := mongo.Connect(o)", nil},
		"set twice in a row":       {one + "h := `localhost:27017`; h = `db.example`; o.SetHosts([]string{h}); c, _ := mongo.Connect(o)", nil},
		"a list in parens, keyed":  {one + "o.SetHosts(([]string{0: `db.example`})); c, _ := mongo.Connect(o)", nil},
		"a post that must run":     {"h := `localhost:27017`; o := options.Client(); for i := 0; i < 1; i, h = i+1, `db.example` {}; o.SetHosts([]string{h}); c, _ := mongo.Connect(o)", nil},
		"the body before the post": {"h := `localhost:27017`; o := options.Client(); var c *mongo.Client; for i := 0; i < 1; i, h = i+1, `db.example` { o.SetHosts([]string{h}); c, _ = mongo.Connect(o) }", []string{"a/a_test.go has 1"}},
		"a post after a break":     {"h := `localhost:27017`; o := options.Client().SetHosts([]string{h}); for i := 0; i < 1; i, h = i+1, `db.example` { break }; o.SetHosts([]string{h}); c, _ := mongo.Connect(o)", []string{"a/a_test.go has 1"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			said(t, tests(t, code(c.body)), c.want)
		})
	}
}
