package publish

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
)

var version = regexp.MustCompile(`^v(0|[1-9]\d{0,5})\.(0|[1-9]\d{0,5})\.(0|[1-9]\d{0,5})$`)

func find(libs []Library, repo string) (Library, bool) {
	i := slices.IndexFunc(libs, func(l Library) bool { return l.Repo == strings.ToLower(repo) })
	if i < 0 {
		return Library{}, false
	}
	return libs[i], true
}

// allowed says why p may not be published for this task; nil = it may. The review
// that counts here is one that would let the commit ship: an ok on exactly this
// commit, by a known reviewer, with no later "back".
func allowed(ctx context.Context, libs []Library, verdicts Verdicts, t *taskmodel.Task, p *taskmodel.Publish) error {
	if _, ok := find(libs, p.Repo); !ok {
		return errx.Validation(fmt.Sprintf("publish: %q is not a library that iamhero publishes here", p.Repo))
	}
	if !version.MatchString(p.Version) {
		return errx.Validation("publish: the version looks like v1.2.3")
	}
	if !gitsha.Full(p.SHA) {
		return errx.Validation("publish: sha is the full id of the reviewed commit, 40 characters")
	}
	said, err := verdicts.Verdicts(ctx, []bson.ObjectID{t.ID})
	if err != nil {
		return fmt.Errorf("reviews of the task: %w", err)
	}
	all := make([]release.Verdict, 0, len(said))
	for _, c := range said {
		all = append(all, release.VerdictOf(t.Key, c))
	}
	if b := release.JudgeHead(t.Key, p.SHA, all); b != nil {
		return errx.Validation(fmt.Sprintf("publish: %s has no ok review on %s that counts (%s). Get the review first", p.SHA[:12], t.Key, b.Reason))
	}
	return nil
}
