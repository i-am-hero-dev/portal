package codelimits

import "testing"

// Replacing one address leaves the local address beside it.
func TestTests_AnotherLocalAddressSurvivesAReplacement(t *testing.T) {
	t.Parallel()
	const head = "package a\n\nimport \"github.com/redis/go-redis/v9\"\n\nfunc TestA(t *testing.T) { l, n := \"localhost:6379\", \"127.0.0.1:1\"; "
	counted := []string{"a/a_test.go has 1"}
	for name, c := range map[string]struct {
		setup, asked string
		want         []string
	}{
		"beside a promoted field": {"s := box{Options: redis.Options{Addr: l}}; s.Other.Addr = n", "&redis.Options{Addr: s.Addr}", counted},
		"beside an element":       {"s := []redis.Options{{Addr: l}, {}}; s[1].Addr = n; i := 0", "&s[i]", counted},
		"the only one":            {"s := []redis.Options{{Addr: l}}; s[0].Addr = n; i := 0", "&s[i]", nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			src := head + c.setup + "; redis.NewClient(" + c.asked + ").Ping(ctx) }\n"
			said(t, tests(t, map[string]string{"a/a_test.go": src}), c.want)
		})
	}
}

// A key of a map of interfaces is its type and its value: 'a' and 97 are two keys.
func TestTests_KeysOfAMapOfInterfacesKeepTheirTypes(t *testing.T) {
	t.Parallel()
	const head = mongoHead + "c, _ := mongo.Connect(); "
	counted := []string{"a/a_test.go has 1"}
	for name, c := range map[string]struct {
		setup, asked string
		want         []string
	}{
		"the rune, written first": {"m := map[any]*mongo.Client{'a': c, 97: nil}", "m['a']", counted},
		"the int, written after":  {"m := map[any]*mongo.Client{'a': c, 97: nil}", "m[97]", nil},
		"the rune, written after": {"m := map[any]*mongo.Client{97: nil, 'a': c}", "m['a']", counted},
		"the int, written first":  {"m := map[any]*mongo.Client{97: nil, 'a': c}", "m[97]", nil},
		"a rune is an int32":      {"m := map[any]*mongo.Client{'a': c}", "m[int32(97)]", counted},
		"two widths":              {"m := map[any]*mongo.Client{int32(0): c, int64(0): nil}", "m[int64(0)]", nil},
		"written by index":        {"m := map[any]*mongo.Client{}; m['a'] = c", "m['a']", counted},
		"a concrete key converts": {"m := map[int64]*mongo.Client{'a': c}", "m[97]", counted},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			said(t, tests(t, map[string]string{"a/a_test.go": head + c.setup + "; " + c.asked + ".Ping(ctx, nil) }\n"}), c.want)
		})
	}
}
