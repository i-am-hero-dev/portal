package codelimits

import "testing"

// A data field named Client is not a factory method: what it holds is passed on.
func TestTests_DefaultOptionsInAClientField(t *testing.T) {
	t.Parallel()
	const (
		mongoSetup = "s := struct{ Client *opts.ClientOptions }{Client: opts.Client()}; "
		pinged     = "; c.Ping(ctx, nil) }\n"
	)
	for name, body := range map[string]string{
		"an inline struct":    "c, _ := mongo.Connect(struct{ Client any }{Client: opts.Client()}.Client)",
		"in parentheses":      mongoSetup + "c, _ := mongo.Connect((s).Client)",
		"through a pointer":   mongoSetup + "p := &s; c, _ := mongo.Connect((*p).Client)",
		"a pointer as it is":  mongoSetup + "p := &s; c, _ := mongo.Connect(p.Client)",
		"an inline Redis one": "c := redis.NewClient(struct{ Client *redis.Options }{Client: &redis.Options{}}.Client)",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			src := "package a\n\nimport (\n\t" + mongoImport + "\topts \"" + driverOptions + "\"\n\t\"github.com/redis/go-redis/v9\"\n)\n\n" +
				"func TestA(t *testing.T) { " + body + pinged
			said(t, tests(t, map[string]string{"a/a_test.go": src}), []string{"a/a_test.go has 1"})
		})
	}
}
