package codelimits

import "testing"

// What the reader cannot place or order stays: none of these dials is lost.
func TestTests_AnUnsureWriteKeepsTheLocalAddress(t *testing.T) {
	t.Parallel()
	const head = "package a\n\nimport \"github.com/redis/go-redis/v9\"\n\ntype pair struct{ O, N redis.Options }\n\n" +
		"func TestA(t *testing.T) { l, n := \"localhost:6379\", \"127.0.0.1:1\"; " +
		"L, N := redis.Options{Addr: l}, redis.Options{Addr: n}; "
	for name, c := range map[string]struct{ setup, dialled string }{
		"beside an unknown key":    {"s := []redis.Options{x.First: L, 0: L}; s[0] = N", "&s[i]"},
		"beside an unknown name":   {"name := \"b\"; s := map[string]redis.Options{name: L, \"a\": L}; s[\"a\"] = N", "s[name]"},
		"beside an appended one":   {"s := []redis.Options{N}; s = append(s, L); s[0] = L; s[0] = N", "&redis.Options{Addr: s[1].Addr}"},
		"beside one of a call":     {"s := mk(l); s.O = L; s.O = N", "&redis.Options{Addr: s.N.Addr}"},
		"a pointer moved later":    {"b := redis.Options{}; p := &b; p.Addr = l; if ci { p = &N }", "&redis.Options{Addr: p.Addr}"},
		"the other target written": {"x, b := redis.Options{}, redis.Options{}; p := &b; if ci { p = &x }; p.Addr = n; x.Addr = l", "&redis.Options{Addr: p.Addr}"},
		"a jump over a pointer":    {"o := L; p := &o; goto dial; p.Addr = n; dial: _ = p", "&redis.Options{Addr: o.Addr}"},
		"a jump over a whole":      {"s := pair{O: L}; goto dial; s.O = N; dial: _ = s", "&redis.Options{Addr: s.O.Addr}"},
		"a field named as a const": {"s := box{C: L}", "&s.C"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{
				"a/a_test.go": head + c.setup + "; redis.NewClient(" + c.dialled + ").Ping(ctx) }\n",
				"a/b_test.go": "package a\n\nconst C = 1\n\ntype box struct{ C any }\n",
			}
			said(t, tests(t, files), []string{"a/a_test.go has 1"})
		})
	}
}
