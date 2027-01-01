package handlers_test

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tasktier"
)

// The live check answers with the issue list only, each issue with its line,
// and stores nothing; a valid text says how many tiers it has.
func TestTierCheck_ListsIssuesWithLinesAndStoresNothing(t *testing.T) {
	sets := &fakeSets{}
	app, pid := newApp(t, sets)
	bad := "tiers:\n  - name: fix\n    describe: A fix.\n    paths: [\"docs/[\"]\n"

	for _, path := range []string{"/settings/tiers/check", "/projects/" + pid + "/tiers/check"} {
		code, body := do(t, app, http.MethodPost, path, url.Values{"text": {bad}})
		assert.Equal(t, 200, code, path)
		assert.Contains(t, body, `class="t-yaml-res"`, path)
		assert.NotContains(t, body, `id="tier-check"`, "the live region stays in the page; only its content comes back")
		assert.Contains(t, body, "line 4: paths:", path)
		assert.Contains(t, body, `data-bad-lines="4"`, path)
		assert.NotContains(t, body, "<textarea", "only the check block comes back")
	}
	assert.Empty(t, sets.saved, "a check never saves")

	good := "tiers:\n  - name: fix\n    describe: A fix.\n  - name: feature\n    describe: New.\n"
	_, body := do(t, app, http.MethodPost, "/settings/tiers/check", url.Values{"text": {good}})
	assert.Contains(t, body, "✓ valid · 2 tiers")
	assert.Contains(t, body, `data-bad-lines=""`)
	assert.Empty(t, sets.saved)
}

// A project the caller cannot see is a 404 on the check, as on the page.
func TestTierCheck_UnknownProjectIsNotFound(t *testing.T) {
	app, _ := newApp(t, &fakeSets{})
	code, _ := do(t, app, http.MethodPost, "/projects/"+bson.NewObjectID().Hex()+"/tiers/check", url.Values{"text": {"tiers: []"}})
	assert.Equal(t, 404, code)
}

// The text is the owner's but is echoed in issue messages: it comes out
// escaped.
func TestTierCheck_EscapesTheText(t *testing.T) {
	app, _ := newApp(t, &fakeSets{})
	_, body := do(t, app, http.MethodPost, "/settings/tiers/check", url.Values{"text": {"tiers:\n  - name: \"<img src=x onerror=alert(1)>\"\n    describe: d\n"}})
	assert.NotContains(t, body, "<img src=x")
	assert.Contains(t, body, "&lt;img src=x onerror=alert(1)&gt;")
}

// The page opens with the check of the stored set and the field wired to
// the check route.
func TestTierEditor_PageOpensCheckedAndWired(t *testing.T) {
	app, pid := newApp(t, &fakeSets{})
	_, body := do(t, app, http.MethodGet, "/settings/tiers", nil)
	assert.Contains(t, body, "✓ valid · ")
	assert.Contains(t, body, `hx-post="/settings/tiers/check"`)
	assert.Contains(t, body, `data-yaml-editor`)
	assert.Contains(t, body, `id="tier-check" class="t-yaml-check" role="status" aria-live="polite"`)

	_, body = do(t, app, http.MethodGet, "/projects/"+pid+"/tiers", nil)
	assert.Contains(t, body, `hx-post="/projects/`+pid+`/tiers/check"`)
}

// A reaction added in the editor is counted and gives the set a new version,
// while typing and after Save.
func TestTierEditor_AddedReactionIsShownWithANewVersion(t *testing.T) {
	const plain = "tiers:\n  - name: contract\n    describe: Changes the API.\n"
	const added = plain + "    reactions:\n      - review: security\n"
	version := func(text string) string {
		set, issues := tasktier.ParseYAML([]byte(text))
		assert.Empty(t, issues)
		return set.Version()
	}
	assert.NotEqual(t, version(plain), version(added))

	sets := &fakeSets{}
	app, pid := newApp(t, sets)
	for _, base := range []string{"/settings/tiers", "/projects/" + pid + "/tiers"} {
		_, body := do(t, app, http.MethodPost, base+"/check", url.Values{"text": {plain}})
		assert.Contains(t, body, "✓ valid · 1 tier · version "+version(plain), base)
		_, body = do(t, app, http.MethodPost, base+"/check", url.Values{"text": {added}})
		assert.Contains(t, body, "✓ valid · 1 tier · 1 review · version "+version(added), base)
		_, body = do(t, app, http.MethodPost, base, url.Values{"text": {added}})
		assert.Contains(t, body, "Saved.", base)
		assert.Contains(t, body, "- review: security", base)
		assert.Contains(t, body, "1 review · version "+version(added), base)
		assert.Equal(t, added, sets.saved, base)

		_, body = do(t, app, http.MethodPost, base, url.Values{"text": {added + "        holds: always\n"}})
		assert.Contains(t, body, "line 6: holds:", base)
		assert.Contains(t, body, "holds: always", "what was typed stays")
	}
}
