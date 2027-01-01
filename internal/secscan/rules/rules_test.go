package rules

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/logmask"
	"iamhero.dev/pkg/safehttp"
)

func TestAdded_NumbersTheLinesOfTheNewFile(t *testing.T) {
	patch := "@@ -1,3 +1,4 @@ func a()\n one\n-two\n+2\n+++ii\n three\n@@ -20 +21,2 @@\n+@@ not a hunk\n+last\r\n\\ No newline at end of file"
	assert.Equal(t, []Line{{2, "2"}, {3, "++ii"}, {21, "@@ not a hunk"}, {22, "last"}}, Added(patch))
	assert.Empty(t, Added(""))
	assert.Empty(t, Added("@@ -1 +0,0 @@\n-gone"))
}

func rulesOf(file, line string) []string {
	out := []string{}
	for _, h := range Check(file, []Line{{No: 7, Text: line}}) {
		out = append(out, h.Rule)
	}
	return out
}

func TestCheck_EverySecretShapeInEveryFile(t *testing.T) {
	url, _ := logmask.URLWithPassword()
	for _, s := range append(logmask.ShapeSamples(), url, "-----BEGIN RSA PRIVATE KEY-----", "-----BEGIN PRIVATE KEY-----", "-----BEGIN PGP PRIVATE KEY BLOCK-----") {
		for _, file := range []string{"a.go", "a_test.go", ".env", "docs/a.md"} {
			assert.Equal(t, []string{Secret}, rulesOf(file, "x "+s), "%s in %s", s, file)
		}
	}
	for _, s := range []string{"the token is in the vault", "https://github.com/acme/shop", "git@github.com:acme/shop.git", "-----BEGIN PUBLIC KEY-----", ""} {
		assert.Empty(t, rulesOf("a.md", s), s)
	}
}

func TestCheck_Exec(t *testing.T) {
	for line, bad := range map[string]bool{
		`exec.Command("git", "status")`:                          false,
		`exec.Command("git", "say \"hi\"")`:                      false,
		"exec.Command(`git`)":                                    false,
		`exec.CommandContext(ctx, "git", "status").Run()`:        false,
		`exec.CommandContext(t.Context(), "git")`:                false,
		`exec.Command(name)`:                                     true,
		`exec.Command("git", ref)`:                               true,
		`exec.Command("git", args...)`:                           true,
		`exec.Command("sh", "-c", "ls "+dir)`:                    true,
		`exec.CommandContext(ctx, name)`:                         true,
		`exec.CommandContext(ctx,`:                               true,
		`exec.CommandContext(context.WithoutCancel(ctx), "git")`: true,
		`exec.Command("git", "a"); exec.Command(name)`:           true,
		`myexec.Command(name)`:                                   false,
		`exec.Commander(name)`:                                   false,
		`// the output of exec.LookPath`:                         false,
	} {
		assert.Equal(t, bad, len(rulesOf("a.go", line)) == 1, line)
	}
	assert.Empty(t, rulesOf("a_test.go", `exec.Command(name)`))
	assert.Empty(t, rulesOf("a.md", `exec.Command(name)`))
}

func TestCheck_Webhook(t *testing.T) {
	for _, u := range []string{"http://example.com/in", "https://localhost/in", "https://10.0.0.1/in", "ftp://example.com"} {
		assert.Equal(t, []string{Webhook}, rulesOf("a.yaml", `webhookURL: "`+u+`"`), u)
		assert.Empty(t, rulesOf("a.yaml", `url: "`+u+`"`), "no webhook: %s", u)
		assert.Empty(t, rulesOf("a_test.go", `webhook("`+u+`")`), "a test: %s", u)
		assert.Empty(t, rulesOf("a_templ.go", `webhook := "`+u+`"`), "generated: %s", u)
	}
	for _, u := range safehttp.AcceptedURLs() {
		assert.Empty(t, rulesOf("a.yaml", `Webhook: "`+u+`"`), u)
	}
	assert.Empty(t, rulesOf("a.go", "// a webhook without an address"))
	for l, bad := range map[string]bool{`"https://%s/hook"`: false, `"https://example.com:${PORT}/"`: false, `"https://example.com/%s/in"`: false,
		`"https://localhost:%d/hook"`: true, `"https://127.0.0.1:${PORT}/x"`: true, `"https://10.0.0.1?id=${x}"`: true,
		`"http://%s/hook"`: true, `"https://10.0.0.1/%s"`: true} {
		assert.Equal(t, bad, len(rulesOf("a.go", "webhook := "+l)) == 1, l)
	}
}

func TestCheck_Pages(t *testing.T) {
	for _, l := range []string{`<script>`, `<SCRIPT type="module">`, `<script src="/a.js"></script><script>go()`, `<a onclick="go()">`, `<a href="javascript:go()">`, `<p hx-on:click="go()">`, `<script`, `<script type="module"`, `script greet(name string) {`, `<a onclick=go()>`, `<a onclick = { go() }>`} {
		assert.Equal(t, []string{Script}, rulesOf("a.templ", l), l)
		assert.Empty(t, rulesOf("a.html", l), l)
	}
	for _, l := range []string{`<script src="/a.js"></script>`, `<p>on = off</p>`[:3], `<p class="button">`, `ongoing = true`, `<script src="/a.js"`, `the script greets you`} {
		assert.Empty(t, rulesOf("a.templ", l), l)
	}
	assert.Equal(t, []string{Raw}, rulesOf("a.templ", `@templ.Raw(s)`))
	assert.Equal(t, []string{Raw}, rulesOf("a.go", `return templ.Raw(s)`))
	assert.Empty(t, rulesOf("a_templ.go", `return templ.Raw(s)`), "generated from the page, which is checked")
}

func TestSays_NamesEveryRule(t *testing.T) {
	for _, r := range all {
		assert.NotEqual(t, r.name, Says(r.name))
	}
	assert.Equal(t, "older", Says("older"))
}

// Only a secret that a fixed rule found holds its commit.
func TestHolds(t *testing.T) {
	assert.True(t, Holds(Secret, ""))
	assert.False(t, Holds(Secret, "claude"), "a model alone does not stop a release")
	for _, rule := range []string{Exec, Webhook, Script, Raw, "new-rule", "", "Secret", "secrets"} {
		assert.False(t, Holds(rule, ""), rule)
	}
}
