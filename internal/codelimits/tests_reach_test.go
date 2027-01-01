package codelimits

import "testing"

// How a test gets to a server that another function started.
func TestTests_ReachAServer(t *testing.T) {
	t.Parallel()
	const start = "import db \"iamhero.dev/pkg/dockertool/dockermongo\"\n\n"
	for name, c := range map[string]struct {
		files map[string]string
		want  []string
	}{
		"a test of a suite": {map[string]string{
			"a/a_test.go": "package a\n\n" + start + "type S struct{ db int }\n\nfunc (s *S) SetupSuite() { s.db = db.Start() }\n",
			"a/b_test.go": "package a\n\nfunc (s *S) TestNew() { use(s.db) }\n",
			serverFile:    "a/a_test.go 1\n",
		}, []string{"a/b_test.go has 1"}},
		"a test of another suite": {map[string]string{
			"a/a_test.go": "package a\n\n" + start + "type S struct{ db int }\n\nfunc (s *S) SetupSuite() { s.db = db.Start() }\n",
			"a/b_test.go": "package a\n\ntype Q struct{ db int }\n\nfunc (s *Q) TestNew() { use(s.db) }\n",
			serverFile:    "a/a_test.go 1\n",
		}, nil},
		"a variable that TestMain sets": {map[string]string{
			"a/a_test.go": "package a\n\n" + start + "var conn, other int\n\nfunc TestMain(m *testing.M) { c := db.Start(); conn = c.Session(); other = 1 }\n",
			"a/b_test.go": "package a\n\nfunc TestB(t *testing.T) { use(conn) }\n",
			"a/c_test.go": "package a\n\nfunc TestC(t *testing.T) { use(other) }\n",
			serverFile:    "a/a_test.go 1\n",
		}, []string{"a/b_test.go has 1"}},
		"a variable called as its helper": {map[string]string{
			"a/a_test.go": helper,
			"a/b_test.go": "package a\n\nfunc TestB(t *testing.T) { setup := setup(t); use(setup) }\n",
			serverFile:    "a/a_test.go 1\n",
		}, []string{"a/b_test.go has 1"}},
		"what an export_test.go shows": {map[string]string{
			"a/export_test.go": "package a\n\n" + start + "func Setup() { db.Start() }\n",
			"a/b_test.go":      "package a_test\n\nimport \"iamhero.dev/a\"\n\nfunc TestB(t *testing.T) { a.Setup() }\n",
			serverFile:         "a/export_test.go 1\n",
		}, []string{"a/b_test.go has 1"}},
		"the same name in the outside tests": {map[string]string{
			"a/a_test.go": helper,
			"a/b_test.go": "package a_test\n\nfunc setup() {}\n\nfunc TestB(t *testing.T) { setup() }\n",
			serverFile:    "a/a_test.go 1\n",
		}, nil},
		"a helper of an ordinary file": {map[string]string{
			"a/help.go":   "package a\n\n" + start + "func open(t int) { db.Start() }\n",
			"a/a_test.go": "package a\n\nfunc TestA(t *testing.T) { open(1) }\n",
		}, []string{"a/a_test.go has 1"}},
		"a method of a fixture": {map[string]string{
			"a/a_test.go": "package a\n\n" + start + "type fixture struct{}\n\nfunc (f *fixture) start() { db.Start() }\n",
			"a/b_test.go": "package a\n\nfunc TestB(t *testing.T) { f := &fixture{}; f.start() }\n",
			serverFile:    "a/a_test.go 1\n",
		}, []string{"a/b_test.go has 1"}},
		"a method from the outside tests": {map[string]string{
			"a/a.go":      "package a\n\n" + start + "type Fixture struct{}\n\nfunc (Fixture) Start() { db.Start() }\n",
			"a/b_test.go": "package a_test\n\nimport \"iamhero.dev/a\"\n\nfunc TestB(t *testing.T) { a.Fixture{}.Start() }\n",
		}, []string{"a/b_test.go has 1"}},
		"a method of that name of another type": {map[string]string{
			"a/a_test.go": "package a\n\n" + start + "type fixture struct{}\n\nfunc (f *fixture) start() { db.Start() }\n",
			"a/b_test.go": "package a\n\ntype clock struct{}\n\nfunc (clock) start() {}\n\nfunc TestB(t *testing.T) { clock{}.start() }\n",
			serverFile:    "a/a_test.go 1\n",
		}, nil},
		"a dot import": {map[string]string{
			"a/a_test.go": "package a\n\nimport . \"iamhero.dev/pkg/dockertool/dockermongo\"\n\nfunc TestA(t *testing.T) { Start() }\n",
		}, []string{"a/a_test.go has 1"}},
		"an address of this machine": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"github.com/redis/go-redis/v9\"\n\nfunc TestA(t *testing.T) { redis.NewClient(&redis.Options{Addr: \"localhost:6389\"}) }\n",
		}, []string{"a/a_test.go has 1"}},
		"options in a variable": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"github.com/redis/go-redis/v9\"\n\nfunc TestA(t *testing.T) { opts := &redis.Options{Addr: \"localhost:6379\"}; redis.NewClient(opts).Ping(ctx) }\n",
		}, []string{"a/a_test.go has 1"}},
		"an address set on a field": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"github.com/redis/go-redis/v9\"\n\nfunc TestA(t *testing.T) { opts := &redis.Options{}; opts.Addr = \"localhost:6379\"; redis.NewClient(opts) }\n",
		}, []string{"a/a_test.go has 1"}},
		"the default address, asked": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"go.mongodb.org/mongo-driver/v2/mongo\"\n\nfunc TestA(t *testing.T) { c, _ := mongo.Connect(); c.Ping(ctx, nil) }\n",
			"a/b_test.go": "package a\n\nimport \"github.com/redis/go-redis/v9\"\n\nfunc TestB(t *testing.T) { redis.NewClient(&redis.Options{}).Ping(ctx) }\n",
		}, []string{"a/a_test.go has 1", "a/b_test.go has 1"}},
		"the default address, not asked": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"go.mongodb.org/mongo-driver/v2/mongo\"\n\nfunc TestA(t *testing.T) { c, _ := mongo.Connect(); use(c) }\n",
		}, nil},
		"the default address, another thing asked": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"go.mongodb.org/mongo-driver/v2/mongo\"\n\nfunc TestA(t *testing.T) { c, _ := mongo.Connect(); use(c); _ = http.Header{}.Get(\"X\") }\n",
		}, nil},
		"the default address, a handle asked": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"go.mongodb.org/mongo-driver/v2/mongo\"\n\nfunc TestA(t *testing.T) { c, _ := mongo.Connect(); coll := c.Database(\"d\").Collection(\"c\"); coll.FindOne(ctx, nil) }\n",
		}, []string{"a/a_test.go has 1"}},
		"another address beside it": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"github.com/redis/go-redis/v9\"\n\nfunc TestA(t *testing.T) { var addr, other = \"127.0.0.1:1\", \"localhost:6379\"; use(other); redis.NewClient(&redis.Options{Addr: addr}) }\n",
		}, nil},
		"an address given later or to another one": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"github.com/redis/go-redis/v9\"\n\nfunc TestA(t *testing.T) { addr := \"127.0.0.1:1\"; { addr := \"localhost:6379\"; use(addr) }; redis.NewClient(&redis.Options{Addr: addr}); addr = \"localhost:6379\"; use(addr) }\n",
		}, nil},
		"a header of the same name": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"go.mongodb.org/mongo-driver/v2/mongo\"\n\nfunc TestA(t *testing.T) { c, _ := mongo.Connect(); use(c); { c := http.Header{}; c.Get(\"X\") } }\n",
		}, nil},
		"another client written over it": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"github.com/redis/go-redis/v9\"\n\nfunc TestA(t *testing.T) { c := redis.NewClient(&redis.Options{}); use(c); c = redis.NewClient(&redis.Options{Addr: \"127.0.0.1:1\"}); c.Ping(ctx) }\n",
		}, nil},
		"an address written over": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"github.com/redis/go-redis/v9\"\n\nfunc TestA(t *testing.T) { addr := \"localhost:6379\"; addr = \"127.0.0.1:1\"; redis.NewClient(&redis.Options{Addr: addr}) }\n",
		}, nil},
		"an address of the inner variable": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"github.com/redis/go-redis/v9\"\n\nfunc TestA(t *testing.T) { addr := \"localhost:6379\"; use(addr); { addr := \"127.0.0.1:1\"; redis.NewClient(&redis.Options{Addr: addr}) } }\n",
		}, nil},
		"an address field written over": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"github.com/redis/go-redis/v9\"\n\nfunc TestA(t *testing.T) { o := &redis.Options{Addr: \"127.0.0.1:1\"}; o.Addr = \"localhost:6379\"; o.Addr = \"127.0.0.1:1\"; redis.NewClient(o) }\n",
		}, nil},
		"an address written in a branch": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"github.com/redis/go-redis/v9\"\n\nfunc TestA(t *testing.T) { addr := \"127.0.0.1:1\"; if ci { addr = \"localhost:6379\" }; redis.NewClient(&redis.Options{Addr: addr}) }\n",
		}, []string{"a/a_test.go has 1"}},
		"a client kept in a field": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"go.mongodb.org/mongo-driver/v2/mongo\"\n\nfunc TestA(t *testing.T) { s := &site{}; s.c, _ = mongo.Connect(); s.c.Ping(ctx, nil) }\n",
		}, []string{"a/a_test.go has 1"}},
		"a replaced holder of the client": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"go.mongodb.org/mongo-driver/v2/mongo\"\n\nfunc TestA(t *testing.T) { s := &site{}; s.c, _ = mongo.Connect(); s = other; s.c.Ping(ctx, nil) }\n",
		}, nil},
		"a field beside the client": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"go.mongodb.org/mongo-driver/v2/mongo\"\n\nfunc TestA(t *testing.T) { c, _ := mongo.Connect(); s := site{C: c, H: header}; s.H.Get(\"X\") }\n",
		}, nil},
		"the client through a field": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"go.mongodb.org/mongo-driver/v2/mongo\"\n\nfunc TestA(t *testing.T) { c, _ := mongo.Connect(); s := site{C: c}; o := s; o.C.Ping(ctx, nil) }\n",
		}, []string{"a/a_test.go has 1"}},
		"addresses swapped away": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"github.com/redis/go-redis/v9\"\n\nfunc TestA(t *testing.T) { a, b := \"127.0.0.1:1\", \"localhost:6379\"; a, b = b, a; redis.NewClient(&redis.Options{Addr: b}); use(a) }\n",
		}, nil},
		"addresses swapped in": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"github.com/redis/go-redis/v9\"\n\nfunc TestA(t *testing.T) { a, b := \"localhost:6379\", \"127.0.0.1:1\"; a, b = b, a; redis.NewClient(&redis.Options{Addr: b}); use(a) }\n",
		}, []string{"a/a_test.go has 1"}},
		"options without an address": {map[string]string{
			"a/a_test.go": "package a\n\nimport (\n\t\"go.mongodb.org/mongo-driver/v2/mongo\"\n\t\"go.mongodb.org/mongo-driver/v2/mongo/options\"\n)\n\nfunc TestA(t *testing.T) { c, _ := mongo.Connect(options.Client()); c.Ping(ctx, nil) }\n",
		}, []string{"a/a_test.go has 1"}},
		"options given an address": {map[string]string{
			"a/a_test.go": "package a\n\nimport (\n\t\"go.mongodb.org/mongo-driver/v2/mongo\"\n\t\"go.mongodb.org/mongo-driver/v2/mongo/options\"\n)\n\nfunc TestA(t *testing.T) { o := options.Client(); o.ApplyURI(uri); c, _ := mongo.Connect(o); c.Ping(ctx, nil) }\n",
		}, nil},
		"a default address with other settings": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"github.com/redis/go-redis/v9\"\n\nfunc TestA(t *testing.T) { o := &redis.Options{}; o.DB = 1; redis.NewClient(o).Ping(ctx) }\n",
		}, []string{"a/a_test.go has 1"}},
		"a write to the default address": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"github.com/redis/go-redis/v9\"\n\nfunc TestA(t *testing.T) { redis.NewClient(&redis.Options{}).Del(ctx, \"k\") }\n",
		}, []string{"a/a_test.go has 1"}},
		"hosts in a literal": {map[string]string{
			"a/a_test.go": "package a\n\nimport (\n\t\"go.mongodb.org/mongo-driver/v2/mongo\"\n\t\"go.mongodb.org/mongo-driver/v2/mongo/options\"\n)\n\nfunc TestA(t *testing.T) { c, _ := mongo.Connect(&options.ClientOptions{Hosts: []string{\"db.example:27017\"}}); c.Ping(ctx, nil) }\n",
		}, nil},
		"hosts written later": {map[string]string{
			"a/a_test.go": "package a\n\nimport (\n\t\"go.mongodb.org/mongo-driver/v2/mongo\"\n\t\"go.mongodb.org/mongo-driver/v2/mongo/options\"\n)\n\nfunc TestA(t *testing.T) { o := options.Client(); o.Hosts = []string{\"db.example:27017\"}; c, _ := mongo.Connect(o); c.Ping(ctx, nil) }\n",
		}, nil},
		"hosts of a nested field": {map[string]string{
			"a/a_test.go": "package a\n\nimport (\n\t\"go.mongodb.org/mongo-driver/v2/mongo\"\n\t\"go.mongodb.org/mongo-driver/v2/mongo/options\"\n)\n\nfunc TestA(t *testing.T) { s := struct{ O *options.ClientOptions }{options.Client()}; s.O.Hosts = []string{\"db.example:27017\"}; o := s.O; c, _ := mongo.Connect(o); c.Ping(ctx, nil) }\n",
		}, nil},
		"a local host of a nested field": {map[string]string{
			"a/a_test.go": "package a\n\nimport (\n\t\"go.mongodb.org/mongo-driver/v2/mongo\"\n\t\"go.mongodb.org/mongo-driver/v2/mongo/options\"\n)\n\nfunc TestA(t *testing.T) { s := struct{ O *options.ClientOptions }{options.Client()}; s.O.Hosts = []string{\"localhost:27017\"}; o := s.O; c, _ := mongo.Connect(o); c.Ping(ctx, nil) }\n",
		}, []string{"a/a_test.go has 1"}},
		"hosts written through an alias": {map[string]string{
			"a/a_test.go": "package a\n\nimport (\n\t\"go.mongodb.org/mongo-driver/v2/mongo\"\n\t\"go.mongodb.org/mongo-driver/v2/mongo/options\"\n)\n\nfunc TestA(t *testing.T) { o := options.Client(); p := o; p.Hosts = []string{\"db.example:27017\"}; c, _ := mongo.Connect(o); c.Ping(ctx, nil) }\n",
		}, nil},
		"a local host written through an alias": {map[string]string{
			"a/a_test.go": "package a\n\nimport (\n\t\"go.mongodb.org/mongo-driver/v2/mongo\"\n\t\"go.mongodb.org/mongo-driver/v2/mongo/options\"\n)\n\nfunc TestA(t *testing.T) { o := options.Client(); p := o; p.Hosts = []string{\"localhost:27017\"}; c, _ := mongo.Connect(o); c.Ping(ctx, nil) }\n",
		}, []string{"a/a_test.go has 1"}},
		"hosts set through an alias": {map[string]string{
			"a/a_test.go": "package a\n\nimport (\n\t\"go.mongodb.org/mongo-driver/v2/mongo\"\n\t\"go.mongodb.org/mongo-driver/v2/mongo/options\"\n)\n\nfunc TestA(t *testing.T) { o := &options.ClientOptions{}; p := o; p.SetHosts([]string{\"db.example:27017\"}); c, _ := mongo.Connect(o); c.Ping(ctx, nil) }\n",
		}, nil},
		"a local host set through an alias": {map[string]string{
			"a/a_test.go": "package a\n\nimport (\n\t\"go.mongodb.org/mongo-driver/v2/mongo\"\n\t\"go.mongodb.org/mongo-driver/v2/mongo/options\"\n)\n\nfunc TestA(t *testing.T) { o := &options.ClientOptions{}; p := o; p.SetHosts([]string{\"localhost:27017\"}); c, _ := mongo.Connect(o); c.Ping(ctx, nil) }\n",
		}, []string{"a/a_test.go has 1"}},
		"the client in a struct in a struct": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"go.mongodb.org/mongo-driver/v2/mongo\"\n\nfunc TestA(t *testing.T) { c, _ := mongo.Connect(); s := outer{Inner: site{C: c}}; s.Inner.C.Ping(ctx, nil) }\n",
		}, []string{"a/a_test.go has 1"}},
		"a field beside it, deeper": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"go.mongodb.org/mongo-driver/v2/mongo\"\n\nfunc TestA(t *testing.T) { c, _ := mongo.Connect(); s := outer{Inner: site{C: c, H: header}}; s.Inner.H.Get(\"X\") }\n",
		}, nil},
		"the client by its position": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"go.mongodb.org/mongo-driver/v2/mongo\"\n\nfunc TestA(t *testing.T) { c, _ := mongo.Connect(); s := struct{ C *mongo.Client }{c}; s.C.Ping(ctx, nil) }\n",
		}, []string{"a/a_test.go has 1"}},
		"the client in a slice": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"go.mongodb.org/mongo-driver/v2/mongo\"\n\nfunc TestA(t *testing.T) { c, _ := mongo.Connect(); s := []*mongo.Client{c}; s[0].Ping(ctx, nil) }\n",
		}, []string{"a/a_test.go has 1"}},
		"another element of the slice": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"go.mongodb.org/mongo-driver/v2/mongo\"\n\nfunc TestA(t *testing.T) { c, _ := mongo.Connect(); s := []any{c, header}; s[1].Get(\"X\") }\n",
		}, nil},
		"an address field read again": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"github.com/redis/go-redis/v9\"\n\nfunc TestA(t *testing.T) { o := redis.Options{Addr: \"localhost:6379\"}; o.Addr = \"127.0.0.1:1\"; redis.NewClient(&redis.Options{Addr: o.Addr}) }\n",
		}, nil},
		"the address of a server in this process": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"github.com/redis/go-redis/v9\"\n\nfunc TestA(t *testing.T) { s := run(t); redis.NewClient(&redis.Options{Addr: s.Addr()}).Ping(ctx) }\n",
		}, nil},
		"an address where nobody answers": {map[string]string{
			"a/a_test.go": "package a\n\nimport \"github.com/redis/go-redis/v9\"\n\nfunc TestA(t *testing.T) { redis.NewClient(&redis.Options{Addr: \"127.0.0.1:1\"}) }\n",
		}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			said(t, tests(t, c.files), c.want)
		})
	}
}
