package refresh_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/handlers"
	handlermocks "iamhero.dev/internal/release/handlers/mocks"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/tenant"
)

// held asserts that a commit that was sent back holds everything.
func held(t *testing.T, r records) {
	t.Helper()
	a := offers(t, r, "")
	require.NotNil(t, a.Blocked)
	assert.Equal(t, release.ReasonBack, a.Blocked.Reason)
}

// Every commit of the task was sent back. One Approve on its page at the newest
// one frees the release, and withdrawing it holds the release again.
func TestMarks_ApproveOnTheTaskPage(t *testing.T) {
	r, gh := released(back("DEMO-1", "a"), back("DEMO-1", "b"))
	gh.add("a", "feat: import (DEMO-1)")
	gh.add("b", "fix: import (DEMO-1)")
	r.line = read(t, r, gh)
	held(t, r)

	alone := approves(t, r, sha("b"), "this commit alone")
	r.marks = []model.Mark{alone}
	held(t, r)

	_, err := newSite(t, r).svc.ApproveTask(owner(), project, "bbbbbbb", "DEMO-1", false)
	require.ErrorIs(t, err, release.ErrOtherScope)

	// b is approved alone and a is held: the page still offers the wider approval at
	// b, and its form works.
	row := "/tasks/" + taskIDs["DEMO-1"].Hex() + "/release"
	get := func() *http.Request { return httptest.NewRequest(http.MethodGet, row, http.NoBody) }
	s := newSite(t, r)
	var wide model.Mark
	s.marks.EXPECT().Add(mock.Anything, mock.MatchedBy(func(m *model.Mark) bool { return m.Kind == model.KindApproval })).
		Run(keep(&wide)).Return(nil).Once()
	page := s.page("DEMO-1")
	press := pressEarlier(t, page(get()), row, "b")
	offer := offerAt("b")
	html := page(press)
	assert.NotContains(t, html, offer)
	assert.NotContains(t, html, "SENT BACK")

	r.marks = []model.Mark{alone, wide}
	assert.Equal(t, html, newSite(t, r).page("DEMO-1")(get())+`<p id="release-said" hx-swap-oob="innerHTML">The commit is approved.</p>`, "drawn without another read")
	assert.Nil(t, offers(t, r, "b").Blocked)
	marks := newSite(t, r).state().Marks
	require.Len(t, marks, 2)
	assert.Equal(t, "DEMO-1", marks[1].TaskKey)
	assert.Contains(t, marks[1].Reason, "with the task's earlier commits")

	clears(t, r, owner(), wide, "Alice", true)
	r.marks = []model.Mark{alone}
	held(t, r)
}

// b is the only commit that holds the approved c of DEMO-1. The page of DEMO-1 offers
// the wider approval at c when that frees b, and then its form does.
func TestMarks_ApproveOnTheTaskPage_OtherKindsOfEarlierWork(t *testing.T) {
	for name, tc := range map[string]struct {
		title         string
		twoOK, offers bool
	}{
		"code without a task that DEMO-1 sent back": {"chore: no task", false, true},
		"of two tasks, the other has its ok":        {"feat: import and export (DEMO-1, DEMO-2)", true, true},
		"of two tasks, the other has none":          {"feat: import and export (DEMO-1, DEMO-2)", false, false},
	} {
		t.Run(name, func(t *testing.T) {
			r, gh := released(back("DEMO-1", "b"), back("DEMO-1", "c"))
			if tc.twoOK {
				says(&r, ok("DEMO-2", "b"))
			}
			gh.add("b", tc.title)
			gh.add("c", "fix: import (DEMO-1)")
			r.line = read(t, r, gh)
			alone := approves(t, r, sha("c"), "this commit alone")
			r.marks = []model.Mark{alone}
			a := offers(t, r, "")
			require.NotNil(t, a.Blocked)
			require.Equal(t, sha("b"), a.Blocked.Commit.SHA)

			row := "/tasks/" + taskIDs["DEMO-1"].Hex() + "/release"
			s := newSite(t, r)
			var wide model.Mark
			s.marks.EXPECT().Add(mock.Anything, mock.Anything).Run(keep(&wide)).Return(nil).Once()
			page := s.page("DEMO-1")
			html := page(httptest.NewRequest(http.MethodGet, row, http.NoBody))
			if !tc.offers {
				assert.NotContains(t, html, offerAt("c"))
				_, err := s.svc.ApproveTask(owner(), project, sha("c"), "DEMO-1", true)
				require.NoError(t, err)
				r.marks = []model.Mark{alone, wide}
				offers(t, r, "") // it would free nothing
				return
			}
			assert.NotContains(t, page(pressEarlier(t, html, row, "c")), offerAt("c"))
			r.marks = []model.Mark{alone, wide}
			assert.Nil(t, offers(t, r, "c").Blocked)
		})
	}
}

// keep captures the mark that is stored, with a new id.
func keep(into *model.Mark) func(context.Context, *model.Mark) {
	return func(_ context.Context, m *model.Mark) {
		m.ID = bson.NewObjectID()
		*into = *m
	}
}

// page answers requests of Alice to the release row of the task with its html.
func (s *site) page(key string) func(*http.Request) string {
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(actor.Set(tenant.Set(c.Context(), "alice"), actor.Actor{ID: "alice", Type: actor.TypeUser, Name: "Alice"}))
		return c.Next()
	})
	tasks, rows := handlermocks.NewTasks(s.t), handlermocks.NewRecords(s.t)
	tasks.EXPECT().GetByID(mock.Anything, taskIDs[key].Hex()).Return(task(key), nil).Maybe()
	rows.EXPECT().Get(mock.Anything, taskIDs[key]).Return(nil, delivery.ErrNotFound).Maybe()
	handlers.NewTask(s.svc, tasks, rows).RegisterRoutes(app)
	return func(r *http.Request) string {
		s.t.Helper()
		resp, err := app.Test(r, dockertool.RequestLimit)
		require.NoError(s.t, err)
		body, err := io.ReadAll(resp.Body)
		require.NoError(s.t, err)
		require.NoError(s.t, resp.Body.Close())
		require.Equal(s.t, http.StatusOK, resp.StatusCode, string(body))
		return string(body)
	}
}

func offerAt(letter string) string {
	return `aria-label="Approve earlier work too ` + sha(letter)[:8] + `"`
}

// pressEarlier is what the browser sends for that button, read from the page.
func pressEarlier(t *testing.T, html, row, letter string) *http.Request {
	t.Helper()
	require.Contains(t, html, offerAt(letter))
	form, _, _ := strings.Cut(html, offerAt(letter))
	form = form[strings.LastIndex(form, "<form"):]
	assert.Contains(t, form, `hx-post="`+row+`/marks"`)
	sent := url.Values{"kind": {"approval"}}
	for _, m := range regexp.MustCompile(`<input type="hidden" name="(\w+)" value="(\w*)"`).FindAllStringSubmatch(form, -1) {
		sent.Set(m[1], m[2])
	}
	assert.Equal(t, []string{sha(letter), "task"}, []string{sent.Get("sha"), sent.Get("covers")})
	press := httptest.NewRequest(http.MethodPost, row+"/marks", strings.NewReader(sent.Encode()))
	press.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return press
}
