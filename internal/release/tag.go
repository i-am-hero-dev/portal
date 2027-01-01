package release

import (
	"iamhero.dev/internal/release/model"
)

// TagName is the tag of the release of a commit.
func TagName(sha string) string { return "release/" + sha }

// TagURL is the page of that tag at GitHub.
func TagURL(repo, sha string) string {
	return "https://github.com/" + repo + "/tree/" + TagName(sha)
}

// ProveTag corrects the tag among the steps of one commit. A tag is kept as
// failed when the answer of GitHub was lost, but GitHub may have taken it: a run
// of the deploy workflow since then shows that it did.
func ProveTag(repo string, steps []model.Step) {
	tag := stepOf(steps, model.StepTag)
	if tag == nil || !tag.Failed {
		return
	}
	for _, name := range model.TagRuns() {
		if run := stepOf(steps, name); run != nil && !run.At.Before(tag.At) {
			tag.Failed, tag.Conclusion, tag.URL = false, "success", TagURL(repo, tag.SHA)
			return
		}
	}
}

func stepOf(steps []model.Step, name string) *model.Step {
	for i := range steps {
		if steps[i].Name == name {
			return &steps[i]
		}
	}
	return nil
}
