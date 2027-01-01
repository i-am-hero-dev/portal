package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/release"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/reponame"
)

var _ release.JobLogs = ReleaseAPI{}

// errorBody is how much of a refusal of GitHub is read.
const errorBody = 4 << 10

// errLogMissing: GitHub has no log of the job, or not yet.
var errLogMissing = errors.New("github: no log of the job")

// JobLog implements release.JobLogs. GitHub answers with a redirect to a signed address
// on another host; the client does not send the token there.
func (r ReleaseAPI) JobLog(ctx context.Context, tenantID string, projectID bson.ObjectID, repo string, job int64) (io.ReadCloser, error) {
	owner, name, _ := strings.Cut(repo, "/")
	if !reponame.ValidPart(owner) || !reponame.ValidPart(name) {
		return nil, errx.Validation("bad repo")
	}
	tok, _, err := r.App.mintToken(ctx, &ghinstall.Use{TenantID: tenantID, ProjectID: projectID}, owner, name, map[string]string{permActions: "read"})
	if errors.Is(err, ErrAppNoAccess) || errors.Is(err, ghinstall.ErrNotLent) {
		return nil, release.ErrNoLog.Wrap(err)
	}
	if err != nil {
		return nil, fmt.Errorf("token to read the log of a job: %w", err)
	}
	path := "/repos/" + owner + "/" + name + "/actions/jobs/" + strconv.FormatInt(job, 10) + "/logs"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.App.APIURL+path, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("github request %s: %w", path, err)
	}
	req.Header.Set("Authorization", "token "+tok)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	long := *r.App.http
	long.Timeout = 0 // a log can be large: ctx ends the read
	resp, err := long.Do(req)
	if err != nil {
		var at *url.Error
		if errors.As(err, &at) {
			err = at.Err // the address it names is signed: who has it can read the log
		}
		return nil, fmt.Errorf("github %s: %w", path, err)
	}
	if resp.StatusCode == http.StatusOK {
		return resp.Body, nil
	}
	defer resp.Body.Close() //nolint:errcheck // read-only body
	raw, err := io.ReadAll(io.LimitReader(resp.Body, errorBody))
	if err != nil {
		return nil, fmt.Errorf("github %s: read: %w", path, err)
	}
	if limited := rateLimited(http.MethodGet, path, resp, raw, r.App.now()); limited != nil {
		return nil, limited
	}
	err = fmt.Errorf("github GET %s: %d", path, resp.StatusCode)
	// The host of the logs refuses an address that is too old: the next try gets a new one.
	refused := resp.StatusCode == http.StatusForbidden && resp.Request.URL.Host == req.URL.Host
	if resp.StatusCode == http.StatusGone || refused {
		return nil, release.ErrNoLog.Wrap(err)
	}
	if resp.StatusCode == http.StatusNotFound { // right after the job ended it is not there yet
		return nil, fmt.Errorf("%w: %w", errLogMissing, err)
	}
	return nil, err
}
