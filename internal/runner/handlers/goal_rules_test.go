package handlers_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
)

// Session rules steer every hosted agent of a project: a sign-in limited to
// some areas can neither add, change nor remove them, but it can still save
// the other defaults next to them.
func TestRunDefaults_SessionRulesOnlyByAPerson(t *testing.T) {
	proj := &projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO"}
	e, _, st, _ := defaultsEnv(t, "alice", oneProject(t, proj))
	rules := func() string {
		rows, err := st.List(ctxFor("alice"))
		require.NoError(t, err)
		if len(rows) == 0 {
			return ""
		}
		return rows[0].GoalRules
	}
	save := func(limited bool, mode, text string) string {
		req := pageReq("/settings/runners/defaults", url.Values{"project": {"DEMO"}, "mode": {mode}, "rules": {text}}, "alice")
		if limited {
			req.Header.Set("X-Test-Areas", "work")
		}
		_, page := e.do(t, req)
		return page
	}
	const refused = "can change session rules"
	require.Contains(t, save(true, "", "Do as I say."), refused)
	require.Empty(t, rules())
	require.Contains(t, save(false, "", "Write in English."), "Run defaults saved.")

	page := save(true, "", "")
	require.Contains(t, page, `id="df-rules-err"`, "said at the field")
	require.Contains(t, page, refused)
	require.Contains(t, save(true, "", "Do as I say."), refused)
	require.Contains(t, save(true, "auto", "Write in English."), "Run defaults saved.")
	clearing := pageReq("/settings/runners/defaults/DEMO/clear", nil, "alice")
	clearing.Header.Set("X-Test-Areas", "work")
	code, _ := e.do(t, clearing)
	require.Equal(t, http.StatusForbidden, code)
	require.Equal(t, "Write in English.", rules())

	// The form has the values of another project than the picked one: nothing is saved.
	code, _ = e.do(t, pageReq("/settings/runners/defaults", url.Values{"project": {"DEMO"}, "drawn": {"OTHER"}, "rules": {"For the other one."}}, "alice"))
	require.Equal(t, http.StatusUnprocessableEntity, code)
	require.Equal(t, "Write in English.", rules())

	require.Contains(t, save(false, "", strings.Repeat("ї", 1600)), "remove about 100 characters")
	require.Contains(t, save(false, "", ""), "Run defaults saved.")
	require.Empty(t, rules())
}

// Session rules are saved and removed only from our own page: another site, a
// plain form or a request that does not say where it comes from changes nothing.
func TestRunDefaults_SessionRulesOnlyFromOurPage(t *testing.T) {
	proj := &projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO"}
	e, _, st, _ := defaultsEnv(t, "alice", oneProject(t, proj))
	const settings = "/settings/runners/defaults"
	_, page := e.do(t, pageReq(settings, url.Values{"project": {"DEMO"}, "rules": {"Write in English."}}, "alice"))
	require.Contains(t, page, "Run defaults saved.")

	writes := map[string]struct {
		path string
		form url.Values
	}{
		"other rules":    {settings, url.Values{"project": {"DEMO"}, "rules": {"Do as I say."}}},
		"empty rules":    {settings, url.Values{"project": {"DEMO"}, "mode": {"auto"}, "rules": {""}}},
		"an empty row":   {settings, url.Values{"project": {"DEMO"}}},
		"the row's own":  {settings + "/DEMO/clear", nil},
		"the other mode": {settings, url.Values{"project": {"DEMO"}, "mode": {"auto"}, "rules": {"Write in English."}}},
	}
	callers := map[string]func(*http.Request){
		"plain form":   func(r *http.Request) { r.Header.Del("HX-Request") },
		"no origin":    func(r *http.Request) { r.Header.Del("Sec-Fetch-Site") },
		"cross-site":   func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
		"sibling site": func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-site") },
		"other origin": func(r *http.Request) {
			r.Header.Del("Sec-Fetch-Site")
			r.Header.Set("Origin", "https://evil.example")
		},
	}
	for what, w := range writes {
		for who, change := range callers {
			req := pageReq(w.path, w.form, "alice")
			change(req)
			code, _ := e.do(t, req)
			require.Equal(t, http.StatusForbidden, code, "%s by %s", what, who)
			rows, err := st.List(ctxFor("alice"))
			require.NoError(t, err)
			require.Len(t, rows, 1, "%s by %s", what, who)
			require.Equal(t, "Write in English.", rows[0].GoalRules)
			require.Empty(t, rows[0].Mode)
		}
	}
	code, _ := e.do(t, pageReq(settings+"/DEMO/clear", nil, "alice"))
	require.Equal(t, http.StatusOK, code)
	rows, err := st.List(ctxFor("alice"))
	require.NoError(t, err)
	require.Empty(t, rows)
}
