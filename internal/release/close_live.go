package release

import (
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

const notLiveYet = "is merged and not on production yet: iamhero looks again when the deploy marker has it"

// ErrWaitsForDeploy: nothing but a deploy keeps the task open. The marker of the deploy
// has the task looked at again, so nobody has to be told.
var ErrWaitsForDeploy = errx.Conflict("only its deploy is missing")

// OnlyDeployMissing: the closing rule asks for nothing but the deploy and the checks that
// start with it.
func OnlyDeployMissing(f *CloseFacts, why []string) bool {
	return len(f.notLive()) > 0 && len(why) == 1+len(f.Task.UncheckedSince(f.Delivery.CheckedFrom()))
}

// notLive names the merged pull requests that production does not have yet.
func (f *CloseFacts) notLive() []string {
	if f.Delivery == nil {
		return nil
	}
	var names []string
	for _, p := range f.Delivery.ToDeploy(f.Deployed) {
		names = append(names, "pull request "+(&taskmodel.PullRef{Repo: p.Repo, Number: p.Number}).String())
	}
	return names
}
