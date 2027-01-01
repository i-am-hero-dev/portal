package modelread

import (
	"maps"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/logmask"
)

func TestParts_NoSecretIsLeft(t *testing.T) {
	assert.Contains(t, one(t, "a.yml", "@@ -1 +1 @@\n+pwd: x7").Text, "1 +pwd: ***", "a value that is shorter than its mark")
	cases := maps.Clone(secretDiffs)
	for i, s := range logmask.ShapeSamples() {
		cases["shape "+strconv.Itoa(i)] = "@@ -1 +1 @@\n+x := " + s
	}
	for name, patch := range maps.Clone(cases) {
		cases[name+", removed"] = strings.ReplaceAll(patch, "\n+", "\n-")
	}
	for name, patch := range cases {
		for _, file := range []string{"a.yml", "a.go"} {
			text := one(t, file, patch).Text
			assert.NotContains(t, text, gone, name+" "+file)
			assert.NotContains(t, text, keyLine[:40], name)
			for _, s := range logmask.ShapeSamples() {
				assert.NotContains(t, text, s, name)
			}
		}
	}
	for name, patch := range configDiffs {
		assert.NotContains(t, one(t, "a.yml", patch).Text, gone, name)
		assert.NotContains(t, one(t, "a.xml", strings.ReplaceAll(patch, "\n+", "\n-")).Text, gone, name+", removed")
	}
	for _, sign := range []string{"+", "-", " "} {
		for _, signs := range []string{"!!!", "))]", "}};", "{", ",", "string{"} {
			text := one(t, "a.sh", "@@ -1 +1 @@\n"+sign+"password "+signs).Text
			assert.True(t, strings.HasSuffix(text, "password ***"), "a password of signs only: %s", text)
		}
		text := one(t, "a.go", "@@ -1 +1 @@\n"+sign+"password ))]").Text
		assert.True(t, strings.HasSuffix(text, "password ***"), "in code too: %s", text)
	}
	after := one(t, "a.pem", "@@ -1 +1,3 @@\n+-----BEGIN PRIVATE KEY-----\n+x\n+-----END PRIVATE KEY-----\n+ordinary")
	assert.Contains(t, after.Text, "4 +ordinary", "only the key is hidden")
	code := "+func login(password string) error {\n+\tif password != stored {\n+\t\treturn errDenied\n+\t}\n+case token:\n+\trun(name)\n+\ttokens: 3\n+\trun(name)"
	assert.Equal(t, "=== F1.go\n@@\n1 +func login(password string) error {\n2 +\tif password != ***\n3 +\t\treturn errDenied\n4 +\t}\n"+
		"5 +case ***\n6 +\trun(name)\n7 +\ttokens: ***\n8 +\trun(name)", one(t, "a.go", "@@ -0,0 +1,8 @@\n"+code).Text)
	shown := "=== F1.ts\n@@\n1 +const check = (token) = ***\n2 +  return run(name)\n3 +}\n4 +- ***\n5 +- other: 1"
	assert.Equal(t, shown, one(t, "a.ts", "@@ -0,0 +1,5 @@\n+const check = (token) => {\n+  return run(name)\n+}\n+- token: x\n+- other: 1").Text)
}

// A value that is over does not take the rest of the file with it.
func TestParts_ShowsWhatStandsBehindAValue(t *testing.T) {
	for _, value := range []string{
		"tokenTmpl := template.Must(template.New(\"t\").Parse(`\n+<p>x</p>\n+`))",
		"secretRe := regexp.MustCompile(`a\n+b`)",
		"isQuote := token == '\"'",
		"tokens := []string{\n+\t\"(\",\n+}",
		"tokens := map[string]int{\n+\t\"a\": 1,\n+}",
		"password: |\n+  a\n+  b",
		"password: \"a\n+  b\"",
		"db.SetPassword(ctx,\n+\tname)",
		"func newToken(a, b string) string {\n+\treturn a\n+}",
		"token = \"a\" // it's \"new",
		"PASSWORD=x",
		"<p>billed per token: there</p>\n+<p>a</p>\n+<p>b</p>",
		"token := f(\"PR #1\")",
		"secrets := map[string]int{\n+\t\"a\": 1, // :(\n+}",
		"// apitoken: what \"Revoke\n+// unused",
		"// the token is `x",
		"const tokenLimit = 1<<n",
		"token := next(\"a <<b\")",
		"<section aria-labelledby=\"new-token-h\">\n+  <p>a</p>",
		"err := errors.New(\"no token was given\")",
		"return fmt.Errorf(\"token: %w\", err)",
		"// it's the token of the user",
		"x --password \"a b\"",
		"type Token struct {",
		"x := f(tokens) // don't",
		"maxTokens = 1 << 32",
		"func newToken() func() {\n+\treturn func() {",
		"for _, token := range []string{\n+\t\"a\",\n+} {",
		"templ TokensPanel(data TokensPageData) {",
		"async refreshToken(id) {",
		"describe('token', () => {",
		"func auth(s apitoken.Service) fiber.Handler {\n+\treturn func(c fiber.Ctx) error {",
		"var x = 1 // (a new token) as in the run's",
		"export class Token extends Base {",
		"password string",
		"Password string `json:\"-\"`",
		"const { token } = x",
		"func f(password string, n, m int) {\n+\treturn",
		"$c = ['password' => <<<EOT\n+x\n+EOT];",
	} {
		n := strings.Count(value, "\n") + 2
		text := one(t, "a.go", "@@ -0,0 +1,9 @@\n+"+value+"\n+ordinary(1)").Text
		assert.True(t, strings.HasSuffix(text, "\n"+strconv.Itoa(n)+" +ordinary(1)"), text)
	}
}
