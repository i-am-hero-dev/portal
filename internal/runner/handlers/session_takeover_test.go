package handlers_test

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/handlers"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// sessionMachines are the paired runners of the env, as its registry has them.
func sessionMachines(t *testing.T, e **env) *svcmocks.SessionRunners {
	t.Helper()
	m := svcmocks.NewSessionRunners(t)
	m.EXPECT().FindActive(forAlice()).RunAndReturn(func(ctx context.Context) ([]*model.Runner, error) {
		return (*e).store.FindActive(ctx)
	}).Maybe()
	m.EXPECT().FindByID(forAlice(), mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID) (*model.Runner, error) {
		all, err := (*e).store.FindActive(ctx)
		for _, r := range all {
			if r.ID == id {
				return r, nil
			}
		}
		return nil, errors.Join(runner.ErrNotFound, err)
	}).Maybe()
	return m
}

// takeOverPage is handoffEnv with its session page.
type takeOverPage struct {
	*env
	tok, base, path string
	r               *model.Run
	report          func(epoch, state, folder string) (int, proto.ReportReply)
}

func newTakeOverPage(t *testing.T, herdr string) *takeOverPage {
	t.Helper()
	p := &takeOverPage{}
	// The one run of the test: the hosted session of its task.
	theRun := mock.MatchedBy(func(r *model.Run) bool { return r.TenantID == "alice" && r.ID == p.r.ID })
	store := svcmocks.NewSessionViewStore(t)
	store.EXPECT().SessionPage(forAlice(), theRun, service.SessionWindow, mock.MatchedBy(func(after *int64) bool {
		return after == nil || *after == 0
	})).Return(model.SessionPage{}, nil).Maybe()
	store.EXPECT().SentCommands(forAlice(), theRun).Return(nil, true, nil).Maybe()
	e, tasks := runEnvOn(t, newRunStore(t), nil, nil, []func(*handlers.Handler){func(h *handlers.Handler) {
		h.SetSessionReader(service.SessionReader{Runners: sessionMachines(t, &p.env), Runs: lastRuns, Tasks: lateTasks(t, &lastTasks), Store: store})
	}})
	p.env = e
	p.tok, p.base, p.r, p.report = handoffOn(t, e, tasks, herdr)
	p.path = "/runner-sessions/" + p.r.ID.Hex()
	return p
}

func (p *takeOverPage) page(t *testing.T) string {
	t.Helper()
	code, body := p.do(t, formReq(http.MethodGet, p.path, nil, "alice"))
	require.Equal(t, http.StatusOK, code, body)
	return body
}

// press is the button of the session page: the route of the task page.
func (p *takeOverPage) press(t *testing.T) string {
	t.Helper()
	req := pageReq(p.base+"/"+p.r.ID.Hex()+"/takeover", nil, "alice")
	req.Header.Set("HX-Target", "session-takeover")
	code, body := p.do(t, req)
	require.Equal(t, http.StatusOK, code, body)
	require.Contains(t, body, `id="session-takeover"`)
	require.NotContains(t, body, `id="task-runs"`)
	return body
}

const takeOverButton = `<button[^>]* id="session-takeover-button"`

var takeVersion = regexp.MustCompile(`name="take" value="([0-9a-f]+)"`)

func (p *takeOverPage) refresh(t *testing.T, version string) string {
	t.Helper()
	req := formReq(http.MethodGet, p.path+"?v=3&after=0&take="+version, nil, "alice")
	req.Header.Set("HX-Request", "true")
	req.Header.Set("HX-Target", "runner-session")
	code, body := p.do(t, req)
	require.Equal(t, http.StatusOK, code, body)
	return body
}

// The turn ends first; then the session opens on its machine, once.
func TestSessionPageTakeOver_AfterThisTurn(t *testing.T) {
	p := newTakeOverPage(t, "ok")
	page := p.page(t)
	require.Regexp(t, takeOverButton+`[^>]*>\s*Take over after this turn`, page)
	require.Contains(t, page, "Let the agent finish this turn, then open its session in herdr on studio?")
	version := takeVersion.FindStringSubmatch(page)
	require.Len(t, version, 2)
	require.NotContains(t, p.refresh(t, version[1]), `id="session-takeover"`, "an unchanged button keeps its focus")

	body := p.press(t)
	require.Contains(t, body, "opens in herdr on studio when this turn ends")
	require.NotRegexp(t, takeOverButton, body)
	require.True(t, stored(t, p.r).TakeOverAfter)
	require.False(t, stored(t, p.r).CancelRequested, "the agent finishes its turn")
	require.Contains(t, p.refresh(t, version[1]), "when this turn ends", "another open page follows")

	p.report("4", model.RunExited, "")
	p.report("4", model.RunCleaned, "/data/runs/x")
	require.Contains(t, p.page(t), "taken over: opens in herdr on studio")
	_, take := p.lease(t, p.tok)
	require.True(t, take.TakeOver)
	require.Equal(t, handoffSession, take.ResumeSession)
	page = p.page(t)
	require.Contains(t, page, "taken over: open in herdr on studio")
	require.NotRegexp(t, takeOverButton, page)
}

func TestSessionPageTakeOver_EndedSession(t *testing.T) {
	p := newTakeOverPage(t, "ok")
	p.report("4", model.RunExited, "")
	p.report("4", model.RunCleaned, "/data/runs/x")
	require.Regexp(t, takeOverButton+`[^>]*>\s*Take over in herdr`, p.page(t))
	require.Contains(t, p.press(t), "taken over: opens in herdr on studio")
	_, take := p.lease(t, p.tok)
	require.Equal(t, handoffSession, take.ResumeSession)
}

// Asked for, but the runner kept no conversation: the page says so.
func TestSessionPageTakeOver_NotKept(t *testing.T) {
	p := newTakeOverPage(t, "ok")
	p.press(t)
	p.report("4", model.RunExited, "")
	p.report("4", model.RunCleaned, "")
	page := p.page(t)
	require.Contains(t, page, "was not kept on studio")
	require.NotRegexp(t, takeOverButton, page)
}

func TestSessionPageTakeOver_RefusedWithoutATerminal(t *testing.T) {
	p := newTakeOverPage(t, "warn")
	page := p.page(t)
	require.Contains(t, page, "where herdr does not work")
	require.NotRegexp(t, takeOverButton, page)
	body := p.press(t) // a page opened before herdr broke
	require.Contains(t, body, `role="alert"`)
	require.Contains(t, body, "where herdr does not work")
	require.False(t, stored(t, p.r).TakeOverAfter)
}

// The machine was away when the button was pressed. Once it is back, the next
// refresh brings the button again: the page shows a refusal, not the button.
func TestSessionPageTakeOver_BackAfterARefusedPress(t *testing.T) {
	p := newTakeOverPage(t, "ok")
	require.NoError(t, lastRuns.Set(context.Background(), "alice", p.r.ID, bson.D{{Key: "state", Value: model.RunOffline}}))
	body := p.press(t)
	require.Contains(t, body, "which is offline")
	require.NotRegexp(t, takeOverButton, body)
	version := takeVersion.FindStringSubmatch(body)
	require.Len(t, version, 2, "the answer carries what the page shows now")
	require.NoError(t, lastRuns.Set(context.Background(), "alice", p.r.ID, bson.D{{Key: "state", Value: model.RunRunning}}))
	require.Regexp(t, takeOverButton, p.refresh(t, version[1]))
}

// Another site or a plain form post changes nothing, whatever it targets.
func TestSessionPageTakeOver_OnlyFromOurPage(t *testing.T) {
	p := newTakeOverPage(t, "ok")
	req := formReq(http.MethodPost, p.base+"/"+p.r.ID.Hex()+"/takeover", nil, "alice")
	req.Header.Set("HX-Target", "session-takeover")
	code, _ := p.do(t, req)
	require.Equal(t, http.StatusForbidden, code)
	require.False(t, stored(t, p.r).TakeOverAfter)
}

// The session itself was the last run of the day. It still opens by hand: the
// agent is stopped by then, and the session was counted when it started.
func TestSessionPageTakeOver_NoRunsLeftToday(t *testing.T) {
	p := newTakeOverPage(t, "ok")
	lastService.SetEntitlements(usedUp(t))
	require.Contains(t, p.press(t), "when this turn ends")
	p.report("4", model.RunExited, "")
	p.report("4", model.RunCleaned, "/data/runs/x")
	require.Contains(t, p.page(t), "taken over: opens in herdr on studio")
	_, take := p.lease(t, p.tok)
	require.Equal(t, handoffSession, take.ResumeSession)
}

// Another agent took the task during the turn. Nothing opens, and both pages
// say why; the button stays for another try.
func TestSessionPageTakeOver_RefusedAfterTheTurn(t *testing.T) {
	p := newTakeOverPage(t, "ok")
	p.press(t)
	from := p.r.CreatedAt.Add(-time.Minute)
	lastTasks.claim(p.r.TaskID.Hex(), &taskmodel.Claim{ActorID: "bot-2", ActorName: "other agent", ClaimedAt: from, ExpiresAt: from.Add(time.Hour)})
	p.report("4", model.RunExited, "")
	p.report("4", model.RunCleaned, "/data/runs/x")
	require.Contains(t, stored(t, p.r).Reason, "not taken over: ")
	page := p.page(t)
	require.Contains(t, page, "not taken over: ")
	require.Contains(t, page, "other agent")
	require.Regexp(t, takeOverButton, page)
	_, line := p.do(t, formReq(http.MethodGet, p.base, nil, "alice"))
	require.Contains(t, line, "not taken over: ")
}
