package codelimits

import "testing"

// A holder type of another file is unknown to the follower, its field is still a field.
func TestTests_ClientFieldsDeclaredElsewhere(t *testing.T) {
	t.Parallel()
	const holders = "package a\n\nimport (\n\topts \"" + driverOptions + "\"\n\t\"github.com/redis/go-redis/v9\"\n)\n\n" +
		"type Holder struct{ Client *opts.ClientOptions }\n\ntype Cache struct{ Client *redis.Options }\n"
	for name, body := range map[string]string{
		"an inline Mongo literal": "c, _ := mongo.Connect(Holder{Client: opts.Client()}.Client)",
		"a pointer to a literal":  "c, _ := mongo.Connect((&Holder{Client: opts.Client()}).Client)",
		"a held literal":          "h := Holder{Client: opts.Client()}; c, _ := mongo.Connect(h.Client)",
		"an inline Redis literal": "c := redis.NewClient(Cache{Client: &redis.Options{}}.Client)",
		"a held Redis literal":    "h := Cache{Client: &redis.Options{}}; c := redis.NewClient(h.Client)",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			src := "package a\n\nimport (\n\t" + mongoImport + "\topts \"" + driverOptions + "\"\n\t\"github.com/redis/go-redis/v9\"\n)\n\n" +
				"func TestA(t *testing.T) { " + body + "; c.Ping(ctx, nil) }\n"
			said(t, tests(t, map[string]string{"a/a.go": holders, "a/a_test.go": src}), []string{"a/a_test.go has 1"})
		})
	}
}
