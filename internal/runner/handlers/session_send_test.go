package handlers_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/utc"
)

func TestWebSend_CardFollowsTheMessage(t *testing.T) {
	a := newApprovalEnv(t)
	asked := a.queues(t)
	page := ""
	dockertool.WithinBudget(t, 80*time.Millisecond, func() { page = a.page(t) })
	require.Contains(t, page, "Message to the agent")
	version := between(t, page, `sent&#34;:&#34;`, `&#34;`)
	require.NotContains(t, a.refresh(t, version), "session-send", "an unchanged panel is not redrawn")

	id := hex()
	const text = "look at <b>this</b> <script>alert(1)</script>"
	code, body := a.send(t, "alice", "messages", id, text, 1)
	require.Equal(t, http.StatusOK, code, body)
	require.Contains(t, body, ">queued<")
	require.Contains(t, body, "look at &lt;b&gt;this&lt;/b&gt; &lt;script&gt;")
	require.NotContains(t, body, "<script>")
	_, body = a.send(t, "alice", "messages", id, text, 1)
	require.Equal(t, 1, strings.Count(body, ">queued<"), "the form sent twice")

	require.Len(t, *asked, 1, "queued once")
	q := (*asked)[0]
	require.Equal(t, []string{proto.CommandEnqueue, id, proto.CommandSteer, text, "alice"}, []string{q.Op, q.ID, q.Kind, q.Text, q.By})
	require.WithinDuration(t, utc.Now().Add(5*time.Minute), q.Expires, time.Minute)
	require.Len(t, a.audits, 1)
	require.Equal(t, []string{"session_command", "alice", "alice"}, []string{a.audits[0].ObjectResource, a.audits[0].UserID, a.tenants[0]})

	a.state(proto.CommandSending)
	require.Contains(t, a.page(t), ">sending<")
	a.state(proto.CommandDelivered)
	redrawn := a.refresh(t, version)
	require.Contains(t, redrawn, ">delivered<")
	require.NotContains(t, redrawn, `id="session-message-text"`, "a refresh leaves what is being written")
	a.state(proto.CommandExecuted)
	require.Contains(t, a.page(t), ">executed<")
}

func TestWebSend_UncertainIsShownAndNotRepeated(t *testing.T) {
	a := newApprovalEnv(t)
	a.queues(t)
	a.send(t, "alice", "messages", hex(), "one more thing", 1)
	a.state(proto.CommandUncertain)
	page := a.page(t)
	require.Contains(t, page, ">uncertain<")
	require.Contains(t, page, "not sent again by itself")
}

// The agent has exited: the page says so at once and nothing is queued.
func TestWebSend_DeadSession(t *testing.T) {
	for name, tc := range map[string]struct {
		change []bson.E
		want   string
	}{
		"exited":   {[]bson.E{{Key: "state", Value: model.RunExited}}, "The session is not running. Nothing was sent."},
		"failed":   {[]bson.E{{Key: "state", Value: model.RunFailed}, {Key: "live", Value: false}}, "The session is not running. Nothing was sent."},
		"offline":  {[]bson.E{{Key: "state", Value: model.RunOffline}}, "The runner is offline. Nothing was sent."},
		"stopping": {[]bson.E{{Key: "cancelRequested", Value: true}}, "The session is stopping. Nothing was sent."},
		"closed":   {nil, "Nothing was sent."},
	} {
		t.Run(name, func(t *testing.T) {
			a := newApprovalEnv(t)
			version := between(t, a.page(t), `sent&#34;:&#34;`, `&#34;`)
			if name == "closed" { // only the store knows that the list is closed
				a.queues(t)
				a.refuses("The session takes no more messages. Nothing was sent.")
			} else { // and no other case reaches the store at all
				a.set(t, tc.change...)
			}
			code, body := a.send(t, "alice", "messages", hex(), "half a day of thoughts", 1)
			require.Equal(t, http.StatusOK, code, body)
			require.Contains(t, body, tc.want)
			require.Contains(t, body, "half a day of thoughts</textarea>", "the text is not lost")
			require.NotContains(t, body, `id="session-sent"><h3`)
			require.Empty(t, a.audits)
			if name != "closed" {
				redrawn := a.refresh(t, version)
				require.NotRegexp(t, `<button[^>]*session-send-button`, redrawn)
				require.Contains(t, redrawn, "No message can be sent.")
				require.NotContains(t, redrawn, `id="session-message-text"`)
				require.NotContains(t, a.page(t), `id="session-message-text"`, "a new visit finds no field")
			}
		})
	}
}

// Nothing here reaches the store: the mock takes no command.
func TestWebSend_RefusedAtDispatch(t *testing.T) {
	a := newApprovalEnv(t)
	set := func(k, v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(k, v) }
	}
	for _, form := range []string{"messages", "retry"} {
		for name, tc := range map[string]struct {
			who    string
			epoch  int
			id     string
			change []func(*http.Request)
			want   int
		}{
			"another tenant":  {"bob", 1, hex(), nil, http.StatusNotFound},
			"API token":       {"alice", 1, hex(), []func(*http.Request){set("X-Test-Token", "1")}, http.StatusForbidden},
			"cross-site":      {"alice", 1, hex(), []func(*http.Request){set("Sec-Fetch-Site", "cross-site")}, http.StatusForbidden},
			"plain form post": {"alice", 1, hex(), []func(*http.Request){func(r *http.Request) { r.Header.Del("HX-Request") }}, http.StatusForbidden},
			"made-up id":      {"alice", 1, "x", nil, http.StatusUnprocessableEntity},
			"old lease":       {"alice", 2, hex(), nil, http.StatusOK},
		} {
			t.Run(fmt.Sprintf("%s %s", form, name), func(t *testing.T) {
				code, body := a.send(t, tc.who, form, tc.id, "hello", tc.epoch, tc.change...)
				require.Equal(t, tc.want, code, body)
				if code == http.StatusOK {
					require.Contains(t, body, "out of date")
				}
			})
		}
	}
	code, _ := a.send(t, "alice", "messages", hex(), " \n ", 1)
	require.Equal(t, http.StatusUnprocessableEntity, code)
	code, _ = a.send(t, "alice", "messages", hex(), strings.Repeat("я", 9000), 1)
	require.Equal(t, http.StatusUnprocessableEntity, code)
}
