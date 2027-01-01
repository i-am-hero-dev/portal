package access_test

import (
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/apitoken"
	tokenmodel "iamhero.dev/internal/apitoken/model"
)

const payload = `<img src=x onerror=alert(1)>`

func TestPage_ThreeCardsEachWithANoteAndTheCodeCardFirst(t *testing.T) {
	e := newEnv(t)
	e.sessions.rows = append(e.sessions.rows, session1("s1", "Chrome on macOS"))
	e.tokens.list = []*tokenmodel.Token{token("hook @ MacBook", "ihr_aaaa", apitoken.PurposeComputer), token("backup script", "ihr_bbbb", "")}
	r := e.get(t, "/settings/access", false)
	require.Equal(t, http.StatusOK, r.status)

	code, browsers, computers, tokens := strings.Index(r.body, `id="code-h"`), strings.Index(r.body, `id="browsers-h"`), strings.Index(r.body, `id="computers-h"`), strings.Index(r.body, `id="tokens-h"`)
	assert.True(t, 0 < code && code < browsers && browsers < computers && computers < tokens, "code card, then Browsers, Computers, API tokens")
	assert.Equal(t, 4, strings.Count(r.body, `class="t-note"`), "one note under each of the four cards")
	assert.Contains(t, r.body, `data-testid="tokens-manage"`)
	assert.Contains(t, r.body, `href="/settings/tokens"`)
	assert.Contains(t, r.body, `hx-delete="/auth/sessions/s1"`)
	assert.Contains(t, r.body, "help-access")
	assert.Contains(t, r.body, "looked up by itself")
	// Browsers and Computers no longer carry their own Approve/Connect actions.
	assert.NotContains(t, r.body, `data-testid="approve-link"`)
	assert.NotContains(t, r.body, `href="/settings/hook-login"`)
	assert.Contains(t, r.body, `data-code-lookup`)
	assert.Contains(t, r.body, `hx-trigger="submit, lookup"`)
	assert.NotContains(t, r.body, `data-autofocus`, "the first paint does not steal focus")
}

func TestPage_ComputerTokensAreNotApiTokensAndTheOtherWayAround(t *testing.T) {
	e := newEnv(t)
	e.tokens.list = []*tokenmodel.Token{token("hook @ MacBook", "ihr_aaaa", apitoken.PurposeComputer), token("backup script", "ihr_bbbb", "")}
	body := e.get(t, "/settings/access", false).body
	split := strings.Index(body, `id="tokens-h"`)
	require.Positive(t, split)
	computers, tokens := body[strings.Index(body, `id="computers-h"`):split], body[split:]
	assert.Contains(t, computers, "hook @ MacBook")
	assert.Contains(t, computers, `hx-delete="/settings/hook-login/tokens/`)
	assert.NotContains(t, computers, "backup script")
	assert.Contains(t, tokens, "backup script")
	assert.NotContains(t, tokens, "hook @ MacBook")
}

func TestPage_ApiTokenCardIsCompactAndPointsToManage(t *testing.T) {
	e := newEnv(t)
	for i := range 11 {
		e.tokens.list = append(e.tokens.list, token("tok"+string(rune('a'+i)), "ihr_x", ""))
	}
	body := e.get(t, "/settings/access", false).body
	assert.Equal(t, 8, strings.Count(body, `data-testid="token-row"`))
	assert.Contains(t, body, "+3 more")
}

// An area-limited sign-in sees only its own browser: computers and tokens
// are blocked for it, so they are neither drawn nor read.
func TestPage_AreaLimitedSeesOnlyTheBrowsersCard(t *testing.T) {
	e := newEnv(t)
	e.sessions.rows = append(e.sessions.rows, session1("mine", "Limited phone"), session1("other", "Owner laptop"))
	e.tokens.list = []*tokenmodel.Token{token("hook @ MacBook", "ihr_aaaa", apitoken.PurposeComputer)}
	r := e.get(t, "/settings/access", true)
	require.Equal(t, http.StatusOK, r.status)
	assert.Contains(t, r.body, `id="browsers-h"`)
	assert.Contains(t, r.body, "Limited phone")
	assert.NotContains(t, r.body, "Owner laptop", "it must not learn about the owner's other devices")
	assert.NotContains(t, r.body, `id="computers-h"`)
	assert.NotContains(t, r.body, `id="tokens-h"`)
	assert.NotContains(t, r.body, "hook @ MacBook")
	assert.Zero(t, e.tokens.calls)
}

// The limited sign-in's note must not point at a card it does not have.
func TestPage_LimitedBrowsersNoteDoesNotMentionComputers(t *testing.T) {
	e := newEnv(t)
	e.sessions.rows = append(e.sessions.rows, session1("mine", "Limited phone"))
	body := e.get(t, "/settings/access", true).body
	assert.Contains(t, body, "This sign-in is limited to areas; computers and tokens need a full sign-in.")
	assert.NotContains(t, body, "see Computers")
	assert.Contains(t, e.get(t, "/settings/access", false).body, "see Computers")
}

func TestBrowsersPage_RedirectsToAccess(t *testing.T) {
	e := newEnv(t)
	r := e.get(t, "/settings/browsers", false)
	assert.Equal(t, http.StatusFound, r.status)
	assert.Equal(t, "/settings/access", r.header.Get("Location"))
}

// Session labels, token names and machine names come from request headers
// and from the other machine: they must come out as text.
func TestPage_EscapesSessionLabelAndTokenNames(t *testing.T) {
	e := newEnv(t)
	e.sessions.rows = append(e.sessions.rows, session1("s1", payload))
	e.tokens.list = []*tokenmodel.Token{token(payload, "ihr_aaaa", apitoken.PurposeComputer), token(payload, "ihr_bbbb", "")}
	body := e.get(t, "/settings/access", false).body
	assert.NotContains(t, body, "<img src=x")
	assert.GreaterOrEqual(t, strings.Count(body, "&lt;img src=x"), 3, "session, computer and token names all show, escaped")
}

// The behaviour that has no inline script: a data attribute on the field and
// a delegated handler in static/js/handlers.js.
func TestCodeLookup_HandlerIsInTheStaticScript(t *testing.T) {
	raw, err := os.ReadFile("../../static/js/handlers.js")
	require.NoError(t, err)
	js := string(raw)
	for _, want := range []string{
		"[data-code-lookup]", "htmx.trigger(el.form, 'lookup')", "length !== 8", "[data-autofocus]", "'access-code'",
		"htmx:confirm", "form[data-code-form]", "A code has 8 characters", // a short code never reaches the server
		"setSelectionRange(f.value.length", "preventScroll: true", "scrollIntoView", // caret at the end, no scroll jump
		"[data-confirm-code]", // stale confirm card removed when the field changes
	} {
		assert.Contains(t, js, want)
	}
}
