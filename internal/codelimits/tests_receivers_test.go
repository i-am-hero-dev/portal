package codelimits

import "testing"

const mongoHead = "package a\n\nimport \"go.mongodb.org/mongo-driver/v2/mongo\"\n\nfunc TestA(t *testing.T) { "

// An element is found by the value of its index, however it is written.
func TestTests_ClientAtAConstantIndex(t *testing.T) {
	t.Parallel()
	const head = mongoHead + "c, _ := mongo.Connect(); const i = 0; "
	counted := []string{"a/a_test.go has 1"}
	for name, c := range map[string]struct {
		setup, asked string
		want         []string
	}{
		"after a sparse key": {"s := []*mongo.Client{2: nil, c}", "s[3]", counted},
		"the gap before it":  {"s := []*mongo.Client{2: nil, c}", "s[1]", nil},
		"a named index":      {"s := []*mongo.Client{c}", "s[i]", counted},
		"written in hex":     {"s := []*mongo.Client{c}", "s[0x0]", counted},
		"a sum":              {"s := []*mongo.Client{c}", "s[0+0]", counted},
		"a named key":        {"s := []*mongo.Client{i: c}", "s[0]", counted},
		"another element":    {"s := []*mongo.Client{c, nil}", "s[i+1]", nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			said(t, tests(t, map[string]string{"a/a_test.go": head + c.setup + "; " + c.asked + ".Ping(ctx, nil) }\n"}), c.want)
		})
	}
}

// The address of a variable keeps what its fields hold.
func TestTests_ClientBehindAPointerField(t *testing.T) {
	t.Parallel()
	const head = mongoHead + "c, _ := mongo.Connect(); v := site{C: c, H: header}; "
	counted := []string{"a/a_test.go has 1"}
	for name, c := range map[string]struct {
		setup, asked string
		want         []string
	}{
		"the client":      {"s := outer{Inner: &v}", "s.Inner.C.Ping(ctx, nil)", counted},
		"in parentheses":  {"s := outer{Inner: (&(v))}", "s.Inner.C.Ping(ctx, nil)", counted},
		"the other field": {"s := outer{Inner: &v}", "s.Inner.H.Get(\"X\")", nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			said(t, tests(t, map[string]string{"a/a_test.go": head + c.setup + "; " + c.asked + " }\n"}), c.want)
		})
	}
}

// A field read again has what it holds now, not what the whole literal once held.
func TestTests_AReplacedNestedAddressIsReread(t *testing.T) {
	t.Parallel()
	const head = "package a\n\nimport \"github.com/redis/go-redis/v9\"\n\nfunc TestA(t *testing.T) { "
	const local, nobody = "localhost:6379", "127.0.0.1:1"
	for _, hosts := range [][2]string{{local, nobody}, {nobody, local}} {
		src := head + "s := box{O: redis.Options{Addr: \"" + hosts[0] + "\"}}; s.O.Addr = \"" + hosts[1] + "\"; " +
			"redis.NewClient(&redis.Options{Addr: s.O.Addr}).Ping(ctx) }\n"
		var want []string
		if hosts[1] == local {
			want = []string{"a/a_test.go has 1"}
		}
		said(t, tests(t, map[string]string{"a/a_test.go": src}), want)
	}
}

// A write by another name of the same options is what a later read sees.
func TestTests_AnAddressReadAfterAWriteByAnotherName(t *testing.T) {
	t.Parallel()
	const head = "package a\n\nimport \"github.com/redis/go-redis/v9\"\n\nfunc TestA(t *testing.T) { l, n := \"localhost:6379\", \"127.0.0.1:1\"; "
	counted := []string{"a/a_test.go has 1"}
	for name, c := range map[string]struct {
		setup, read string
		want        []string
	}{
		"through a pointer":             {"o := redis.Options{Addr: n}; p := &o; p.Addr = l", "o.Addr", counted},
		"the whole through a pointer":   {"o := redis.Options{Addr: n}; p := &o; *p = redis.Options{Addr: l}", "o.Addr", counted},
		"a pointer to a field":          {"s := box{O: redis.Options{Addr: n}}; p := &s.O; p.Addr = l", "s.O.Addr", counted},
		"a copied pointer":              {"p := &redis.Options{Addr: n}; q := p; q.Addr = l", "p.Addr", counted},
		"read by the pointer":           {"o := redis.Options{Addr: n}; p := &o; o.Addr = l", "p.Addr", counted},
		"replaced, read by the pointer": {"o := redis.Options{Addr: l}; p := &o; o.Addr = n", "p.Addr", nil},
		"written in a branch":           {"o := opts(l); if x { o.Addr = n }", "o.Addr", counted},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			src := head + c.setup + "; redis.NewClient(&redis.Options{Addr: " + c.read + "}).Ping(ctx) }\n"
			said(t, tests(t, map[string]string{"a/a_test.go": src}), c.want)
		})
	}
}
