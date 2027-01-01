package mcpserver

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	taskmodel "iamhero.dev/internal/task/model"
)

func TestSharedCitation(t *testing.T) {
	for _, tc := range []struct {
		name, a, b string
		want       bool
	}{
		{"browser queue vs accounting", "A finished import of a catalog waits hours for its upload: every session queues for the one image slot of the thumbnail worker on the server", "Removing one coupon ends the session's cart total of another coupon it still holds, so the rest of that order costs nothing", false},
		{"short generic overlap", "One session blocks uploads", "One session loses costs", false},
		{"key in both titles", "DEMO-321 session blocks uploads", "DEMO-321 session loses costs", false},
		{"sparse overlap", "Check browser memory after each long deployment on shared hosts", "Record memory usage for new database worker before every deployment under load", false},
		{"function words after a login", "Session list is empty after login", "Session cost is lost after release", false},
		{"function words of a time", "Upload fails when the session ends", "Costs are missing when the session restarts", false},
		{"function words in Ukrainian", "Сесія зникає після входу коли", "Сесія губить вартість після релізу коли", false},
		{"same failure", "Retry stale verdict after merge", "Wrong stale verdict blocks deployment", true},
		{"exact", "One session", "One session", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &taskmodel.Task{Title: tc.a, Description: "Seen on DEMO-321"}
			b := &taskmodel.Task{Title: tc.b, Description: "Related to DEMO-321"}
			for _, pair := range [][2]*taskmodel.Task{{a, b}, {b, a}} {
				require.Equal(t, tc.want, len(similarOpen(pair[0], []*taskmodel.Task{pair[1]}, demoProjects)) > 0)
			}
		})
	}
}

// Pull requests of two repositories are two changes, prepositions and conjunctions are no
// topic, and the white space in "PR #42" says nothing.
func TestSharedPullRequest(t *testing.T) {
	const (
		web, api = "https://github.com/acme-co/web-app/pull/42", "https://github.com/acme/api/pull/42"
		site     = "https://github.com/acme/web/pull/42"
		unless   = "Session freezes unless login succeeds"
		rise     = "Session costs rise unless deployment stops"
		long     = "Check browser memory after each long deployment on shared hosts "
		other    = "Record memory usage for new database worker before every deployment under load "
		freezes  = "Session freezes during login after every browser restart"
		costs    = "Session costs rise during deployment before each worker release"
		refused  = "Checkout refuses %s with the newest price list sent it back while the newest price list is ok"
		reports  = "Checkout reports an earlier list as a new rejection while the replacement PR price awaits approval"
		either   = "Session freezes after either login or logout"
		instead  = "Session costs rise after either deployment or restart"
		once     = "sync.Once deadlocks during startup"
		blocking = "Fix sync.Once blocking workers"
	)
	for _, tc := range []struct {
		name, a, b, da, db string
		want               bool
	}{
		{"two repositories", long + web, other + api, "", "", false},
		{"two repositories and a key", long + web, other + api, "DEMO-321", "DEMO-321", false},
		{"two repositories of one owner", long + site, other + api, "", "", false},
		{"two repositories of one owner and a key", long + site, other + api, "DEMO-321", "DEMO-321", false},
		{"a repository named pull", long + "https://github.com/acme/pull/pull/42", other + "PR #42", "", "", true},
		{"a conjunction, a pull request", unless + " across multiple browser windows", rise + " throughout distributed worker clusters", "PR #42", "PR #42", false},
		{"a conjunction, a key", unless, rise, "DEMO-321", "DEMO-321", false},
		{"a conjunction in Ukrainian", "Сесія зникає щоб увійти", "Сесія дорожчає щоб оновитись", "DEMO-321", "DEMO-321", false},
		{"either, a key", either, instead, "DEMO-321", "DEMO-321", false},
		{"either, a longer title", either + " during maintenance", instead + " during restart", "DEMO-321", "DEMO-321", false},
		{"either, a pull request", either + " across multiple browser windows", instead + " throughout distributed worker clusters", "PR #42", "PR #42", false},
		{"a name in code, a key", once, blocking, "DEMO-321", "DEMO-321", true},
		{"a name in code, a pull request", once, blocking, "PR #42", "PR #42", true},
		{"member access, a key", "emitter?.once deadlocks during startup", "Fix emitter?.once blocking workers", "DEMO-321", "DEMO-321", true},
		{"member access, a pull request", "emitter?.once deadlocks during startup", "Fix emitter?.once blocking workers", "PR #42", "PR #42", true},
		{"an arrow", "emitter->once deadlocks during startup", "Fix emitter->once blocking workers", "DEMO-321", "DEMO-321", true},
		{"a space before the dot", "emitter .once deadlocks during startup", "Fix emitter .once blocking workers", "DEMO-321", "DEMO-321", true},
		{"a space after the dot", "emitter. once deadlocks during startup", "Fix emitter. once blocking workers", "PR #42", "PR #42", true},
		{"a newline after the dot", "emitter.\nonce deadlocks during startup", "Fix emitter.\nonce blocking workers", "DEMO-321", "DEMO-321", true},
		{"a sentence break, a key", "Session freezes. After login restart browser", "Session costs rise. After deployment inspect invoices", "DEMO-321", "DEMO-321", false},
		{"a sentence break reversed, a key", "Session costs rise. After deployment inspect invoices", "Session freezes. After login restart browser", "DEMO-321", "DEMO-321", false},
		{"a sentence break, a pull request", "Session freezes. After login restart browser", "Session costs rise. After deployment inspect invoices", "PR #42", "PR #42", false},
		{"a sentence break reversed, a pull request", "Session costs rise. After deployment inspect invoices", "Session freezes. After login restart browser", "PR #42", "PR #42", false},
		{"a type in backticks, a key", "`Either` parser rejects malformed input", "Fix `Either` parser throwing exceptions", "DEMO-321", "DEMO-321", true},
		{"a type in backticks, a pull request", "`Either` parser rejects malformed input", "Fix `Either` parser throwing exceptions", "PR #42", "PR #42", true},
		{"one repository", long + api, other + api, "", "", true},
		{"a number names the repository's", long + api, other + "PR #42", "", "", true},
		{"prepositions, a key", freezes, costs, "DEMO-321", "DEMO-321", false},
		{"prepositions, a pull request", freezes, costs, "PR #42", "PR #42", false},
		{"more prepositions", "Session freezes across windows without поміж", "Session costs rise across clusters without поміж", "PR #42", "PR #42", false},
		{"a tab", fmt.Sprintf(refused, "PR\t#42"), reports, "", "PR\t#42", true},
		{"a newline", fmt.Sprintf(refused, "PR\n#42"), reports, "", "PR\n#42", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &taskmodel.Task{Title: tc.a, Description: tc.da}
			b := &taskmodel.Task{Title: tc.b, Description: tc.db}
			for _, pair := range [][2]*taskmodel.Task{{a, b}, {b, a}} {
				require.Equal(t, tc.want, len(similarOpen(pair[0], []*taskmodel.Task{pair[1]}, demoProjects)) > 0)
			}
		})
	}
}

// demoProjects is a tenant with the project DEMO, whose keys are references.
var demoProjects = projectIndex{"demo": {Key: "DEMO"}}
