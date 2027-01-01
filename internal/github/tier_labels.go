package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tierlabel"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/reponame"
)

// TierLabelAPI lets the tier labels be written as the GitHub App.
type TierLabelAPI struct{ App *AppClient }

var _ tierlabel.GitHub = TierLabelAPI{}

// Open is MergeAPI.Open: the same token and the same permission.
func (a TierLabelAPI) Open(ctx context.Context, tenantID string, projectID bson.ObjectID, repo string) (tierlabel.Repo, error) {
	r, err := MergeAPI(a).Open(ctx, tenantID, projectID, repo)
	if err != nil {
		return nil, err
	}
	m, ok := r.(mergeRepo)
	if !ok {
		return nil, fmt.Errorf("repo %q cannot be labelled", repo)
	}
	return m, nil
}

// MakeLabel creates a label of the repo. One that exists (422) and a refusal (403, 404)
// are no error: the label is then put on as GitHub has it or makes it.
func (r mergeRepo) MakeLabel(ctx context.Context, name, color string) error {
	if !reponame.ValidPart(r.owner) || !reponame.ValidPart(r.name) || name == "" {
		return errx.Validation("bad repo or label")
	}
	path := fmt.Sprintf("/repos/%s/%s/labels", r.owner, r.name)
	status, err := r.app.call(ctx, http.MethodPost, path, "token "+r.token, map[string]string{"name": name, "color": color}, nil)
	switch status {
	case http.StatusUnprocessableEntity, http.StatusForbidden, http.StatusNotFound:
		var limited *RateLimitError
		if errors.As(err, &limited) {
			return err // a rate limit has the status of a refusal and is none
		}
		return nil
	}
	return err
}

// PullLabels says whether the pull request is open and which labels it has.
func (r mergeRepo) PullLabels(ctx context.Context, number int) (open bool, labels []string, err error) {
	pr, err := r.app.GetPR(ctx, r.token, r.owner, r.name, number)
	if errors.Is(err, errNoPR) {
		return false, nil, nil // nothing to label, now or at the next pass
	}
	if err != nil {
		return false, nil, err
	}
	for _, l := range pr.Labels {
		labels = append(labels, l.Name)
	}
	return pr.State == "open", labels, nil
}
