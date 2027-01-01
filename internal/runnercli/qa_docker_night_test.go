//go:build night

package runnercli

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/dockertool"
)

// shopApp is an app with two accounts: only the owner may add to the list. A login of
// anybody else is refused.
const shopApp = `package main

import (
	"fmt"
	"html"
	"net/http"
)

var commit string

func main() {
	items := []string{"tea"}
	who := func(r *http.Request) string {
		c, err := r.Cookie("who")
		if err != nil {
			return ""
		}
		return c.Value
	}
	http.HandleFunc("/up", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "ok") })
	http.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		as := r.URL.Query().Get("as")
		if as != "owner" && as != "member" {
			http.Error(w, "no such account", http.StatusNotFound)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "who", Value: as, Path: "/"})
		http.Redirect(w, r, "/", http.StatusSeeOther)
	})
	http.HandleFunc("/away", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, r.URL.Query().Get("to"), http.StatusSeeOther) })
	http.HandleFunc("/qa/identity", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, "{\"commit\":%q,\"user\":\"u-%s\",\"role\":%q}", commit, who(r), who(r))
	})
	http.HandleFunc("POST /add", func(w http.ResponseWriter, r *http.Request) {
		if who(r) != "owner" {
			http.Error(w, "only the owner adds", http.StatusForbidden)
			return
		}
		items = append(items, r.FormValue("item"))
		http.Redirect(w, r, "/", http.StatusSeeOther)
	})
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, "<!doctype html><title>shop</title><h1>Shop of %s</h1><form method=post action=/add><input name=item aria-label=Item><button>Add</button></form>", who(r))
		for _, it := range items {
			fmt.Fprintf(w, "<p>%s</p>", html.EscapeString(it))
		}
	})
	if err := http.ListenAndServe(":8080", nil); err != nil {
		panic(err)
	}
}
`

const shopCompose = `services:
  web:
    image: alpine:3.22
    volumes: ["./bin:/app:ro"]
    command: ["/app/shop"]
  db:
    image: alpine:3.22
    volumes: ["kept:/kept", "/unnamed"]
    command: ["sh", "-c", "while true; do echo here | nc -l -p 8080; done"]
volumes:
  kept:
`

const shopRealRecipe = `verify:
  image: iamhero/verify-go:3
  commands: ["exit 1"]
  browser:
    compose: shop.yaml
    service: web
    port: 8080
    ready: /up
    build:
      - CGO_ENABLED=0 go build -ldflags "-X main.commit=$(git rev-parse HEAD)" -o bin/shop .
`

type realStage struct {
	*qaStage
	volumes []string // of the database; one has no name that tells whose it is
}

// newRealStage is a stage on Docker: the app is built and started, the browser is the real
// one, and walk stands in for the model.
func newRealStage(t *testing.T, walk func(ask func(words ...string) string)) *realStage {
	t.Helper()
	dockertool.SkipIfUnavailable(t)
	if testing.Short() {
		t.Skip("starts containers")
	}
	for _, image := range []string{WalkImage, "iamhero/verify-go:3"} {
		if err := exec.Command("docker", "image", "inspect", image).Run(); err != nil {
			t.Skip("Docker is not here, or " + image + " is not built into it")
		}
	}
	s := &realStage{qaStage: newQAStage(t)}
	for name, text := range map[string]string{"main.go": shopApp, "go.mod": "module shop\n\ngo 1.26\n", "shop.yaml": shopCompose} {
		commitFile(t, s.origin, name, text, name)
	}
	s.run.ID = bson.NewObjectID().Hex()
	s.run.QA.SHA = commitFile(t, s.origin, ".iamhero/run.yaml", shopRealRecipe, "the epic")
	s.run.QA.Roles[0].Login, s.run.QA.Roles[1].Login = "/login?as=owner", "/login?as=member"
	commitFile(t, s.origin, "main.go", "package main\n\nfunc main() { panic(1) }\n", "main went on")
	s.loop.qaTools = func(v *verifier) {
		v.docker = func(ctx context.Context, args ...string) (string, int, error) {
			if args[0] == "network" && args[1] == "connect" { // the app is up, and no role is signed in yet
				db := checkPrefix + s.run.ID + "-qa-db-1"
				s.noteVolumes(exec.CommandContext(ctx, "docker", "inspect", "--format", "{{range .Mounts}}{{.Name}} {{end}}", db)) //nolint:gosec // G204: the test's own name
			}
			return dockerCLI(ctx, args...)
		}
	}
	s.loop.StartAgent = func(ctx context.Context, a *AgentRun) (<-chan error, func(), error) {
		walk(func(words ...string) string {
			out, err := exec.CommandContext(ctx, filepath.Join(a.Workspace, "browser"), words...).CombinedOutput() //nolint:gosec // G204: the test's own words
			t.Logf("%s: %v\n%s", strings.Join(words, " "), err, out)
			return string(out)
		})
		return s.agent(ctx, a)
	}
	return s
}

// noteVolumes keeps what inspect says the database has mounted: nobody can tell once it is
// removed.
func (s *realStage) noteVolumes(inspect *exec.Cmd) {
	s.t.Helper()
	names, err := outputWords(inspect)
	assert.NoError(s.t, err)
	s.volumes = names
}

func (s *realStage) assertNothingLeft() {
	s.t.Helper()
	assert.Empty(s.t, strings.TrimSpace(dockerLeftovers(s.t, "ps", "-a", s.run.ID)), "containers")
	assert.Empty(s.t, strings.TrimSpace(dockerLeftovers(s.t, "network", "ls", s.run.ID)), "networks")
	assert.Empty(s.t, strings.TrimSpace(dockerLeftovers(s.t, "volume", "ls", s.run.ID)), "volumes")
	assert.NoDirExists(s.t, filepath.Join(s.loop.Cfg.DataDir, reviewsDir, s.run.ID))
	require.Len(s.t, s.volumes, 2, "the database had both volumes")
	all, err := outputWords(exec.Command("docker", "volume", "ls", "-q"))
	require.NoError(s.t, err)
	assert.Empty(s.t, survivors(s.volumes, all), "volumes of the database that are left")
}

func TestQAWalk_RealDocker(t *testing.T) {
	t.Parallel()
	var s *realStage
	s = newRealStage(t, func(ask func(words ...string) string) {
		name := checkPrefix + s.run.ID + "-qa"
		nets, err := exec.Command("docker", "inspect", "--format", "{{range $k, $v := .NetworkSettings.Networks}}{{$k}} {{end}}", name+"-browser").Output() //nolint:gosec // G204: the test's own name
		assert.NoError(t, err)
		assert.Equal(t, name+"-walk", strings.TrimSpace(string(nets)), "the browser is not where the database is")

		assert.Contains(t, ask("owner", "open", "/"), "Shop of owner")
		assert.Contains(t, ask("member", "open", "/"), "Shop of member")
		assert.Contains(t, ask("member", "send", "POST", "/add", "item=coffee"), "403")
		ask("owner", "send", "POST", "/add", "item=milk")
		assert.Contains(t, ask("member", "open", "/"), "milk")

		reaches := func(from, host, port string) bool {
			return exec.Command("docker", "exec", from, "nc", "-z", "-w", "3", host, port).Run() == nil //nolint:gosec // G204: the test's own words
		}
		dbIP, err := exec.Command("docker", "inspect", "--format", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", name+"-db-1").Output() //nolint:gosec // G204: the test's own name
		assert.NoError(t, err)
		db := strings.TrimSpace(string(dbIP))
		assert.True(t, reaches(name+"-web-1", "db", "8080"), "the app has its database")
		assert.True(t, reaches(name+"-browser", "web", "8080"), "the browser has the app")
		for _, host := range []string{"db", db, "host.docker.internal", "1.1.1.1", "example.com"} {
			for _, port := range []string{"8080", "443"} {
				assert.False(t, reaches(name+"-browser", host, port), "the browser's box reached %s:%s", host, port)
			}
		}
		for _, to := range []string{"http://db:8080/", "http://" + db + ":8080/", "https://1.1.1.1/", "https://example.com/"} {
			assert.Contains(t, ask("owner", "open", "/away?to="+to), "ERR_", "a redirect to %s", to)
		}
	})
	s.work()
	require.Len(t, s.hub.posts, 1, s.reason())
	res := s.hub.result(t, 0)
	assert.Empty(t, res.NotRun)
	assert.Equal(t, s.run.QA.SHA, res.Commit)
	s.assertNothingLeft()
}

func TestQAWalk_RealDockerARoleThatCannotSignIn(t *testing.T) {
	t.Parallel()
	s := newRealStage(t, func(func(...string) string) { t.Error("nobody may walk") })
	s.run.QA.Roles[1].Login = "/login?as=guest"
	s.work()
	require.Len(t, s.hub.posts, 1)
	assert.Contains(t, s.hub.result(t, 0).NotRun, "the role member could not sign in")
	s.assertNothingLeft()
}
