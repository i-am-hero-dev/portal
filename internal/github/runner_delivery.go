package github

import "context"

// RunnerDelivery exposes the App's PR number and URL to run delivery.
type RunnerDelivery struct{ *AppClient }

func (a RunnerDelivery) OpenPR(ctx context.Context, token, owner, name, head, base, title, body string) (number int, url string, err error) {
	pr, err := a.AppClient.OpenPR(ctx, token, owner, name, head, base, title, body)
	if err != nil {
		return 0, "", err
	}
	return pr.Number, pr.URL, nil
}
