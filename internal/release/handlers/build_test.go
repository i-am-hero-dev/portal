package handlers_test

import (
	"context"
	"io"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/handlers"
	"iamhero.dev/pkg/dockertool"
)

// The row offers one more build only of a head with an ok, and the route asks for nothing else.
func TestTask_BuildAgain_NoOK(t *testing.T) {
	r, path := newTaskRig()
	r.rec = &deliverymodel.Delivery{TaskKey: "DEMO-1", PRs: []deliverymodel.PR{{Repo: "acme/app", Number: 7, State: deliverymodel.PROpen, Branch: "hero/DEMO-1", HeadSHA: "a1"}}}
	form := url.Values{"repo": {"acme/app"}, "number": {"7"}, "sha": {"a1"}}

	code, body := r.do(t, "POST", path+"/pulls/build", form)

	assert.Equal(t, 409, code)
	assert.Contains(t, body, "no ok of a review")
	form.Set("sha", "a0")
	_, body = r.do(t, "POST", path+"/pulls/build", form)
	assert.Contains(t, body, "another commit")
}

// reviewed has the ok of the head, which the rig without verdicts does not give.
type reviewed struct{ *taskRig }

func (r reviewed) PullsOf(ctx context.Context, rec *deliverymodel.Delivery) ([]release.Pull, error) {
	pulls, err := r.taskRig.PullsOf(ctx, rec)
	for i := range pulls {
		pulls[i].Reviewed = release.ReviewOK
	}
	return pulls, err
}

func TestTask_BuildAgain(t *testing.T) {
	r, path := newTaskRig()
	r.rec = &deliverymodel.Delivery{TaskKey: "DEMO-1", PRs: []deliverymodel.PR{{Repo: "acme/app", Number: 7, State: deliverymodel.PROpen, Branch: "hero/DEMO-1", HeadSHA: "a1"}}}

	code, body := r.serve(t, reviewed{r}, path+"/pulls/build", url.Values{"repo": {"acme/app"}, "number": {"7"}, "sha": {"a1"}})

	assert.Equal(t, 200, code)
	assert.Contains(t, body, "The build is asked for.")
	assert.Contains(t, r.calls, "build acme/app 7 a1")
}

// serve posts the form to the handler over these releases.
func (r *taskRig) serve(t *testing.T, releases handlers.TaskReleases, path string, form url.Values) (code int, html string) {
	t.Helper()
	app := fiber.New()
	handlers.NewTask(releases, r, r).RegisterRoutes(app)
	req := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { require.NoError(t, resp.Body.Close()) }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(body)
}
