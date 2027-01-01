package access_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	billingmodel "iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/devicelogin"
	"iamhero.dev/internal/entitlements"
	rmodel "iamhero.dev/internal/runner/model"
	runnerstore "iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/utc"
)

func (e *env) startBrowser(t *testing.T) string {
	t.Helper()
	_, req, err := e.device.Start(context.Background(), "Mozilla/5.0 (Macintosh) Chrome/120", "10.0.0.9")
	require.NoError(t, err)
	return req.UserCode
}

func (e *env) startComputer(t *testing.T, name string) string {
	t.Helper()
	st, err := e.hook.Start(context.Background(), name, "macbook.local", "10.0.0.8", "")
	require.NoError(t, err)
	return st.Code
}

func (e *env) startRunner(t *testing.T) string {
	t.Helper()
	st, err := e.runner.StartPairing(context.Background(), "mac-studio", "studio.local", "10.0.0.7")
	require.NoError(t, err)
	return st.Code
}

// One field, three flows: each code opens the confirm card of its own flow.
func TestCode_BrowserCodeOpensTheBrowserConfirmCard(t *testing.T) {
	e := newEnv(t)
	typed := e.startBrowser(t)
	r := e.code(t, devicelogin.FormatUserCode(typed), false)
	require.Equal(t, http.StatusOK, r.status)
	assert.Contains(t, r.body, `action="/approve"`, "the browser card posts to the /approve flow")
	assert.Contains(t, r.body, `data-testid="user-code"`)
	assert.Contains(t, r.body, "Chrome")
	assert.NotContains(t, r.body, "Give this computer")
	assert.NotContains(t, r.body, "Pair this runner")
	assert.NotContains(t, r.body, "waiting with this code")
	assert.Contains(t, r.body, `data-confirm-code="`+typed+`"`, "the card knows its code, so the page can drop it when the field changes")
	assert.Contains(t, r.body, `data-autofocus`, "focus goes to Approve")
}

func TestCode_ComputerCodeOpensTheComputerConfirmCard(t *testing.T) {
	e := newEnv(t)
	typed := e.startComputer(t, "hook @ MacBook")
	r := e.code(t, typed[:4]+" "+typed[4:], false)
	require.Equal(t, http.StatusOK, r.status)
	assert.Contains(t, r.body, "Give this computer a token?")
	assert.Contains(t, r.body, "hook @ MacBook")
	assert.Contains(t, r.body, "macbook.local")
	assert.Contains(t, r.body, `hx-post="/settings/access/decide"`)
	assert.Contains(t, r.body, "computer with Claude Code")
	assert.NotContains(t, r.body, `action="/approve"`)
	assert.Empty(t, e.minter.made, "a lookup mints nothing")
}

func TestCode_RunnerCodeOpensTheRunnerConfirmCard(t *testing.T) {
	e := newEnv(t)
	typed := e.startRunner(t)
	r := e.code(t, typed, false)
	require.Equal(t, http.StatusOK, r.status)
	assert.Contains(t, r.body, "Pair this runner?")
	assert.Contains(t, r.body, "mac-studio")
	assert.NotContains(t, r.body, "Give this computer")
}

func TestCode_UnknownCodeIsOneErrorInsideTheCard(t *testing.T) {
	e := newEnv(t)
	r := e.code(t, "ZZZZ-2222", false)
	require.Equal(t, http.StatusOK, r.status)
	assert.Contains(t, r.body, `data-testid="code-error"`)
	assert.Contains(t, r.body, "No browser, computer or runner is waiting with this code")
	assert.NotContains(t, r.body, `data-testid="confirm-card"`)
	assert.Contains(t, r.body, `value="ZZZZ-2222"`, "what was typed stays in the field")
}

// If a code ever exists in two stores, each one gets its confirm card.
func TestCode_ACodeInTwoStoresShowsBothCards(t *testing.T) {
	e := newEnv(t)
	const same = "ABCD2345"
	p := &rmodel.Pairing{Code: same, SecretHash: "h1", Name: "dual", Host: "h", IP: "10.0.0.1", CreatedAt: utc.Now(), State: rmodel.PairPending}
	for _, ns := range []string{"hookpair", ""} {
		store := runnerstore.NewNamedPairingStore(e.rdb, ns)
		if ns == "" {
			store = runnerstore.NewPairingStore(e.rdb)
			p = &rmodel.Pairing{Code: same, SecretHash: "h2", Name: "dual", Host: "h", IP: "10.0.0.1", CreatedAt: utc.Now(), State: rmodel.PairPending}
		}
		ok, err := store.Create(context.Background(), p)
		require.NoError(t, err)
		require.True(t, ok)
	}
	body := e.code(t, same, false).body
	assert.Contains(t, body, "Give this computer a token?")
	assert.Contains(t, body, "Pair this runner?")
}

// The Access page has its own lookup budget (20 per 10 minutes per person),
// and says so instead of "not found" when it is used up.
func TestCode_HasItsOwnGenerousBudget(t *testing.T) {
	e := newEnv(t)
	// Distinct codes: the same code is also limited on its own (5 tries).
	typed := func(i int) string { return "ZZZZ22" + devicelogin.UserCodeAlphabet[i:i+2] }
	for i := range 20 {
		assert.Contains(t, e.code(t, typed(i), false).body, "No browser, computer or runner is waiting")
	}
	assert.Contains(t, e.code(t, typed(20), false).body, "Too many tries")
}

// Typos and computer codes used to spend the browser flow's five tries and
// lock real browser codes out. They must not.
func TestCode_TyposDoNotLockBrowserCodesOut(t *testing.T) {
	e := newEnv(t)
	for i := range 8 {
		e.code(t, "ZZZZ22"+devicelogin.UserCodeAlphabet[i:i+2], false)
	}
	e.startComputer(t, "hook @ MacBook")
	assert.Contains(t, e.code(t, e.startBrowser(t), false).body, `action="/approve"`)
}

// Fewer than 8 characters are refused before any limiter or store is
// touched: no try is spent.
func TestCode_ShortCodeIsAValidationAndCostsNoTry(t *testing.T) {
	e := newEnv(t)
	for range 40 {
		r := e.code(t, "AB-12", false)
		assert.Contains(t, r.body, "A code has 8 characters.")
		assert.NotContains(t, r.body, "waiting with this code")
	}
	assert.Contains(t, e.code(t, e.startBrowser(t), false).body, `action="/approve"`, "the budget is untouched")
}

// An area-limited sign-in can approve browsers only: a computer's or runner's
// code is not even looked up for it.
func TestCode_AreaLimitedOnlyFindsBrowsers(t *testing.T) {
	e := newEnv(t)
	computer, runner := e.startComputer(t, "hook @ MacBook"), e.startRunner(t)
	for _, code := range []string{computer, runner} {
		r := e.code(t, code, true)
		assert.Contains(t, r.body, "No browser, computer or runner is waiting")
		assert.NotContains(t, r.body, `data-testid="confirm-card"`)
	}
	assert.Contains(t, e.code(t, e.startBrowser(t), true).body, `action="/approve"`)

	assert.Equal(t, http.StatusForbidden, e.decide(t, "computer", computer, true, true).status)
	assert.Equal(t, http.StatusForbidden, e.decide(t, "runner", runner, true, true).status)
}

func TestDecide_ApproveAnswersInPlaceAndTheCodeIsTaken(t *testing.T) {
	e := newEnv(t)
	typed := e.startComputer(t, "hook @ MacBook")
	r := e.decide(t, "computer", typed, true, false)
	require.Equal(t, http.StatusOK, r.status)
	assert.Contains(t, r.body, `data-testid="access-notice"`)
	assert.Contains(t, r.body, "Approved. The computer collects its token")
	assert.Contains(t, r.body, `data-autofocus`, "the cleared code field takes focus for the next code")
	assert.NotContains(t, r.body, `data-testid="confirm-card"`)

	// The pairing is decided in the real service: the same code is now taken.
	again := e.code(t, typed, false)
	assert.Contains(t, again.body, "already approved or denied")
}

func TestDecide_FullPlanIsNamedAndTheCodeStays(t *testing.T) {
	e := newEnv(t)
	ents, err := entitlements.New(entitlements.Config{Plans: entitlements.StaticPlan(billingmodel.PlanFree), Counters: entitlements.NewMemoryCounters(), Logger: zap.NewNop()})
	require.NoError(t, err)
	ents.SetCounter(entitlements.ResourceRunners, func(context.Context) (int64, error) { return 3, nil })
	e.runner.SetEntitlements(ents)
	code := e.startRunner(t)

	r := e.decide(t, "runner", code, true, false)
	require.Equal(t, http.StatusOK, r.status)
	assert.Contains(t, r.body, "Machine limit reached: your free plan allows 3 runners")
	assert.Contains(t, r.body, "Revoke a runner in Settings → Runners or change the plan")
	assert.Contains(t, r.body, `value="`+devicelogin.FormatUserCode(code)+`"`, "the code stays in the field")
	assert.Contains(t, e.code(t, code, false).body, "Pair this runner", "and can be approved later")
}

func TestDecide_DenyAndUnknownKind(t *testing.T) {
	e := newEnv(t)
	typed := e.startRunner(t)
	r := e.decide(t, "runner", typed, false, false)
	assert.Contains(t, r.body, "Denied.")
	assert.Equal(t, http.StatusUnprocessableEntity, e.decide(t, "browser", typed, true, false).status)
}

func TestCode_MachineNamesAreEscaped(t *testing.T) {
	e := newEnv(t)
	typed := e.startComputer(t, payload)
	body := e.code(t, typed, false).body
	assert.NotContains(t, body, "<img src=x")
	assert.Contains(t, body, "&lt;img src=x")
}
