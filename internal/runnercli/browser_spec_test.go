package runnercli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestBrowserSpec_Fill(t *testing.T) {
	ok := BrowserSpec{Start: "go run ./cmd/hub", Port: 3000}
	require.NoError(t, ok.fill())
	assert.Equal(t, "/", ok.Ready)
	assert.Equal(t, []string{"/"}, ok.Pages)
	assert.Equal(t, defaultBrowserTimeout, ok.Timeout)
	assert.Equal(t, "4G", ok.Memory)

	for name, b := range map[string]BrowserSpec{
		"neither":         {Port: 3000},
		"both":            {Start: "x", Compose: "c.yaml", Service: "app", Port: 3000},
		"no port":         {Start: "x"},
		"compose no svc":  {Compose: "c.yaml", Port: 3000},
		"compose outside": {Compose: "../c.yaml", Service: "app", Port: 3000},
		"page not a path": {Start: "x", Port: 3000, Pages: []string{"http://evil"}},
		"memory nonsense": {Start: "x", Port: 3000, Memory: "lots"},
	} {
		assert.Error(t, b.fill(), name)
	}
}

func TestPlanVerify_BrowserOnly(t *testing.T) {
	var rc Recipe
	require.NoError(t, yaml.Unmarshal([]byte("verify:\n  image: img\n  browser:\n    start: npm start\n    port: 8080\n    pages: [/, /about]\n"), &rc))
	p, err := planVerify(&rc, t.TempDir(), builtinSet())
	require.NoError(t, err)
	require.NotNil(t, p, "a browser block alone is a plan")
	assert.Equal(t, []string{"/", "/about"}, p.Browser.Pages)
	assert.Zero(t, rc.Verify.Browser.Timeout, "the shared recipe is not filled in place")
}

const goodCompose = `
services:
  app:
    build: .
    ports: ["3000:3000"]
    env_file: deploy/test.env
    volumes: ["./static:/app/static:ro", "data:/data"]
  db:
    image: mongo:8
    volumes:
      - type: volume
        source: dbdata
        target: /data/db
volumes:
  data: {}
  dbdata: {}
`

func TestCheckCompose_AllowsRepoPaths(t *testing.T) {
	info, err := checkCompose([]byte(goodCompose))
	require.NoError(t, err)
	assert.Equal(t, []string{"app", "db"}, info.Services)
	assert.Equal(t, map[string]bool{"app": true}, info.Built)
	assert.ElementsMatch(t, []string{"static", "deploy/test.env", ".", "Dockerfile"}, info.Paths)
}

func TestCheckCompose_Refuses(t *testing.T) {
	for name, c := range map[string]string{ //nolint:gosec // G101: compose snippets with the word "secrets", no credentials
		"privileged":       "services:\n  app:\n    image: x\n    privileged: true\n",
		"host network":     "services:\n  app:\n    image: x\n    network_mode: host\n",
		"host bind":        "services:\n  app:\n    image: x\n    volumes: [\"/etc:/etc\"]\n",
		"home bind":        "services:\n  app:\n    image: x\n    volumes: [\"~/.ssh:/root/.ssh\"]\n",
		"up and out":       "services:\n  app:\n    image: x\n    volumes: [\"../other:/o\"]\n",
		"long bind":        "services:\n  app:\n    image: x\n    volumes:\n      - type: bind\n        source: /var/run/docker.sock\n        target: /s\n",
		"secrets":          "services:\n  app:\n    image: x\n    secrets: [k]\n",
		"top secrets":      "secrets:\n  k:\n    file: /k\nservices:\n  app:\n    image: x\n",
		"include":          "include: [../x.yaml]\nservices:\n  app:\n    image: x\n",
		"ext network":      "services:\n  app:\n    image: x\nnetworks:\n  n:\n    external: true\n",
		"bind in disguise": "services:\n  app:\n    image: x\nvolumes:\n  v:\n    driver_opts: {type: none, o: bind, device: /}\n",
		"build outside":    "services:\n  app:\n    build: {context: ..}\n",
		"env outside":      "services:\n  app:\n    image: x\n    env_file: /etc/passwd\n",
		"odd name":         "services:\n  \"App;rm\":\n    image: x\n",
		"no services":      "volumes: {}\n",
		// HERO-329
		"interp volume":    "services:\n  app:\n    image: x\n    volumes: [\"${DATA_DIR}:/data\"]\n",
		"interp long vol":  "services:\n  app:\n    image: x\n    volumes:\n      - type: bind\n        source: ${D}\n        target: /d\n",
		"interp image":     "services:\n  app:\n    image: ${IMG}\n",
		"interp env_file":  "services:\n  app:\n    image: x\n    env_file: ${E}\n",
		"interp build":     "services:\n  app:\n    build: ${B}\n",
		"cgroup":           "services:\n  app:\n    image: x\n    cgroup: host\n",
		"provider":         "services:\n  app:\n    provider: {type: x}\n",
		"post_start":       "services:\n  app:\n    image: x\n    post_start: [{command: id}]\n",
		"pre_stop":         "services:\n  app:\n    image: x\n    pre_stop: [{command: id}]\n",
		"build privileged": "services:\n  app:\n    build: {context: ., privileged: true}\n",
		"build inline":     "services:\n  app:\n    build: {context: ., dockerfile_inline: \"FROM x\"}\n",
		"dockerfile out":   "services:\n  app:\n    build: {context: ., dockerfile: /etc/passwd}\n",
	} {
		_, err := checkCompose([]byte(c))
		assert.Error(t, err, name)
	}
}

func TestComposeOverride(t *testing.T) {
	o := composeOverride(composeInfo{Services: []string{"app", "db"}, Built: map[string]bool{"app": true}}, "2G", "chk_net", nil)
	assert.Contains(t, o, "mem_limit: 2G\n    oom_score_adj: 500\n    build: {network: none}\n  db:", "only the built service builds offline")
	assert.Contains(t, o, "  app:\n    ports: !reset []\n    networks: !override [iamhero_check]\n    mem_limit: 2G\n    oom_score_adj: 500\n")
	assert.Contains(t, o, "  db:\n")
	assert.Contains(t, o, "networks:\n  iamhero_check:\n    external: true\n    name: chk_net\n")
	var m map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(o), &m), "valid YAML")
}

func TestCheckBindSources_RefusesLinks(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "static"), 0o750))
	require.NoError(t, os.Symlink("/etc", filepath.Join(dir, "conf")))
	require.NoError(t, checkBindSources(dir, []string{".", "static", "static/css", "missing/dir"}))
	assert.Error(t, checkBindSources(dir, []string{"conf"}))
	assert.Error(t, checkBindSources(dir, []string{"conf/passwd"}))
}

func TestBrowserNote(t *testing.T) {
	assert.Empty(t, browserNote(nil, nil), "a scratch run has no app")
	ask := browserNote([]string{"a/b"}, []*Recipe{nil})
	assert.Contains(t, ask, "no verify.browser block yet")
	assert.Contains(t, ask, "start: <one command")
	told := browserNote([]string{"a/b"}, []*Recipe{{Verify: &VerifySpec{Browser: &BrowserSpec{Start: "x", Port: 1, Pages: []string{"/", "/today"}}}}})
	assert.Contains(t, told, "checks these pages in a browser")
	assert.Contains(t, told, "/ /today")
	assert.NotContains(t, told, "no verify.browser block")
}

// The repo's own browser block and compose file pass the checks the runner
// applies to them (HERO-303).
func TestOwnRepo_BrowserBlockAndCompose(t *testing.T) {
	raw, err := os.ReadFile("../../.iamhero/run.yaml")
	require.NoError(t, err)
	var rc Recipe
	require.NoError(t, yaml.Unmarshal(raw, &rc))
	p, err := planVerify(&rc, t.TempDir(), builtinSet())
	require.NoError(t, err)
	require.NotNil(t, p.Browser)
	assert.Equal(t, "docker-compose-ui.yaml", p.Browser.Compose)

	compose, err := os.ReadFile("../../" + p.Browser.Compose)
	require.NoError(t, err)
	info, err := checkCompose(compose)
	require.NoError(t, err)
	assert.Contains(t, info.Services, p.Browser.Service)
	assert.Empty(t, info.Built, "nothing is built in the check: the binaries come from verify")
}

// HERO-306: login.post is a path like the pages; it is checked, and the
// browser image gets it as -login-post.
func TestBrowserSpec_Login(t *testing.T) {
	b := BrowserSpec{Start: "x", Port: 3000, Login: &BrowserLogin{Post: "/demo"}}
	require.NoError(t, b.fill())
	bad := BrowserSpec{Start: "x", Port: 3000, Login: &BrowserLogin{Post: "https://evil.example/login"}}
	require.ErrorContains(t, bad.fill(), "must be a path")
	empty := BrowserSpec{Start: "x", Port: 3000, Login: &BrowserLogin{}}
	require.ErrorContains(t, empty.fill(), "login needs post")
}

// HERO-307: with mocks every service gets the proxy env and the CA, and
// mockapot joins the check network as "mocks".
func TestComposeOverride_Mocks(t *testing.T) {
	m := &checkMocks{Dir: "/cache/browser-mocks/x", Container: "x-mocks"}
	o := composeOverride(composeInfo{Services: []string{"app", "db"}}, "2G", "chk_net", m)
	assert.Equal(t, 2, strings.Count(o, `HTTPS_PROXY: "http://mocks:8080"`))
	assert.Contains(t, o, `NO_PROXY: "app,db,localhost,127.0.0.1,mocks"`)
	assert.Contains(t, o, `SSL_CERT_FILE: "/iamhero-mocks-ca.pem"`)
	assert.Contains(t, o, `- "/cache/browser-mocks/x/ca/ca.pem:/iamhero-mocks-ca.pem:ro"`)
	assert.Contains(t, o, "  iamhero-mocks:\n    image: "+BrowserImage)
	assert.Contains(t, o, "container_name: x-mocks")
	assert.Contains(t, o, "aliases: [mocks]")
	var parsed map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(strings.NewReplacer("!reset ", "", "!override ", "").Replace(o)), &parsed), "valid YAML")

	b := BrowserSpec{Start: "x", Port: 1, Mocks: "../etc"}
	require.ErrorContains(t, b.fill(), "mocks")
}

// HERO-329: the Dockerfile is a checked path, so a link there is refused.
func TestCheckCompose_DockerfileIsACheckedPath(t *testing.T) {
	info, err := checkCompose([]byte("services:\n  app:\n    build: {context: web, dockerfile: build/Dockerfile.x}\n"))
	require.NoError(t, err)
	assert.Contains(t, info.Paths, "web/build/Dockerfile.x")
}
