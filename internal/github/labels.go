package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"iamhero.dev/internal/automerge"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/reponame"
)

// addLabel puts a label on a pull request. One that is on already
// starts no workflow.
func (a *AppClient) addLabel(ctx context.Context, token, owner, name string, number int, label string) error {
	path, err := labelsPath(owner, name, number, label)
	if err != nil {
		return err
	}
	status, err := a.call(ctx, http.MethodPost, path, "token "+token, map[string][]string{"labels": {label}}, nil)
	return labelError(status, err)
}

// removeLabel takes a label off a pull request. One that is not on it is no error.
func (a *AppClient) removeLabel(ctx context.Context, token, owner, name string, number int, label string) error {
	path, err := labelsPath(owner, name, number, label)
	if err != nil {
		return err
	}
	status, err := a.call(ctx, http.MethodDelete, path+"/"+url.PathEscape(label), "token "+token, nil, nil)
	if status == http.StatusNotFound {
		return nil
	}
	return labelError(status, err)
}

// labelError tells a refusal, which stays, from a failure that is worth another try. A
// rate limit has the status of a refusal and is none.
func labelError(status int, err error) error {
	var limited *RateLimitError
	if err == nil {
		return nil
	}
	if errors.As(err, &limited) {
		return fmt.Errorf("%w: %w", automerge.ErrLabelNotAsked, err)
	}
	switch status {
	case http.StatusForbidden, http.StatusNotFound, http.StatusGone, http.StatusUnprocessableEntity:
		return fmt.Errorf("%w: %w", automerge.ErrLabelRefused, err)
	}
	return err
}

func labelsPath(owner, name string, number int, label string) (string, error) {
	if !reponame.ValidPart(owner) || !reponame.ValidPart(name) || number <= 0 || label == "" {
		return "", errx.Validation("bad repo, pull request number or label")
	}
	return fmt.Sprintf("/repos/%s/%s/issues/%d/labels", owner, name, number), nil
}
