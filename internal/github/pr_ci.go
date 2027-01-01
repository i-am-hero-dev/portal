package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/delivery/service"
	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/prci"
	"iamhero.dev/internal/prci/runsays"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/reponame"
)

// PRCIAPI reads the check of a pull request as the GitHub App, with a token that can only
// read. CIApps are the apps whose runs count; empty: GitHub Actions.
type PRCIAPI struct {
	App    *AppClient
	CIApps []int64
}

var _ prci.GitHub = PRCIAPI{}

// Result is that of the run that counts at the commit sha.
func (p PRCIAPI) Result(ctx context.Context, tenantID, repo, sha string) (*deliverymodel.CIResult, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return nil, fmt.Errorf("bad repo %q", repo)
	}
	tok, _, err := p.App.BranchReadToken(ctx, ghinstall.PolicyRead(tenantID), owner, name)
	if errors.Is(err, ErrAppNoAccess) || errors.Is(err, ghinstall.ErrNotLent) {
		return nil, fmt.Errorf("%w: %w", delivery.ErrNoAccess, err)
	}
	if err != nil {
		return nil, err
	}
	rules, err := p.App.ciRules(ctx, tok, owner, name)
	if err != nil || rules.Check == "" {
		return nil, err
	}
	runs, err := p.App.runsOfCheck(ctx, tok, owner, name, sha, rules.Check)
	if err != nil {
		return nil, err
	}
	res := p.current(runs, rules.Check)
	if res == nil {
		return nil, nil
	}
	said, err := p.App.annotations(ctx, tok, owner, name, res.RunID)
	if err != nil {
		return nil, err
	}
	told := runsays.Told(said)
	res.Base, res.Tested, res.Failed, res.Error = told.Base, told.Tested, told.Failed, told.Error
	if res.Passed {
		res.Failed, res.Error = "", ""
	}
	return res, nil
}

// current is the run of the check that counts: of those that passed or failed the one that
// started last. nil: there is none.
func (p PRCIAPI) current(runs []CheckRunInfo, check string) *deliverymodel.CIResult {
	var last *deliverymodel.CIResult
	for i := range runs {
		r := &runs[i]
		if r.Name != check || r.Status != "completed" || r.Conclusion != "success" && r.Conclusion != "failure" || !service.TrustedApp(p.CIApps, r.App.ID) {
			continue
		}
		one := &deliverymodel.CIResult{
			RunID: r.ID, Check: r.Name, Passed: r.Conclusion == "success", URL: r.URL,
			StartedAt: r.StartedAt.UTC(), EndedAt: r.CompletedAt.UTC(),
		}
		if last == nil || one.After(last) {
			last = one
		}
	}
	return last
}

// runsOfCheck lists the runs of one check at a commit, those that were started again too:
// GitHub's own "latest" would hide a result behind a later run that was cancelled.
func (a *AppClient) runsOfCheck(ctx context.Context, token, owner, name, sha, check string) ([]CheckRunInfo, error) {
	if !reponame.ValidPart(owner) || !reponame.ValidPart(name) || !gitsha.Full(sha) {
		return nil, errx.Validation("bad repo or commit sha")
	}
	var all []CheckRunInfo
	for page := 1; page <= maxRunPages; page++ {
		var out struct {
			Runs []CheckRunInfo `json:"check_runs"`
		}
		path := "/repos/" + owner + "/" + name + "/commits/" + sha + "/check-runs?filter=all&check_name=" + url.QueryEscape(check) + "&per_page=" + strconv.Itoa(MaxCheckRuns) + "&page=" + strconv.Itoa(page)
		if _, err := a.call(ctx, http.MethodGet, path, "token "+token, nil, &out); err != nil {
			return nil, err
		}
		all = append(all, out.Runs...)
		if len(out.Runs) < MaxCheckRuns {
			return all, nil
		}
	}
	return nil, fmt.Errorf("%s has more than %d runs of the check %s", sha, maxRunPages*MaxCheckRuns, check)
}

// maxRunPages bounds the runs of one check at one commit: each other label that is put on a
// pull request makes a skipped one.
const maxRunPages = 10

// annotations are what a check run says, the first hundred.
func (a *AppClient) annotations(ctx context.Context, token, owner, name string, run int64) ([]runsays.Annotation, error) {
	var out []runsays.Annotation
	path := "/repos/" + owner + "/" + name + "/check-runs/" + strconv.FormatInt(run, 10) + "/annotations?per_page=100"
	if _, err := a.call(ctx, http.MethodGet, path, "token "+token, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}
