package model_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/task/model"
)

func TestFixHandedOver(t *testing.T) {
	const backed, fix = "aaaaaaa1", "bbbbbbb2"
	back := &model.Comment{Review: &model.Review{Verdict: model.ReviewBack, SHA: backed}}
	ok := func(sha string) *model.Comment {
		return &model.Comment{Review: &model.Review{Verdict: model.ReviewOK, SHA: sha}}
	}
	report := func(state, sha string) *model.Comment {
		return &model.Comment{Report: &model.Report{State: state, Commits: []model.CommitRef{{SHA: sha}}}}
	}
	closed := &model.Comment{Report: &model.Report{State: model.ReportReadyForReview, NoCode: true}}
	imported := &model.Comment{MergedFrom: "DEMO-9", Review: ok(backed).Review}
	ready := model.ReportReadyForReview
	for name, c := range map[string]struct {
		said  []*model.Comment
		heads []string
		want  bool
	}{
		"nothing since":                 {said: []*model.Comment{back}},
		"no back on it":                 {said: []*model.Comment{ok(backed)}},
		"an ok of it":                   {said: []*model.Comment{back, ok(backed)}, heads: []string{backed}, want: true},
		"an ok of another commit":       {said: []*model.Comment{back, ok("ccccccc3")}},
		"an imported ok":                {said: []*model.Comment{back, imported}},
		"a report before the back":      {said: []*model.Comment{report(ready, fix), back}},
		"a fix handed over":             {said: []*model.Comment{back, report(ready, fix)}, want: true},
		"the backed commit again":       {said: []*model.Comment{back, report(ready, backed[:7])}},
		"progress is no hand-over":      {said: []*model.Comment{back, report("working", fix)}},
		"the end of the pull request":   {said: []*model.Comment{back, report(ready, fix)}, heads: []string{fix}, want: true},
		"pushed, not handed over":       {said: []*model.Comment{back, report(ready, "ccccccc3")}, heads: []string{fix}},
		"nothing to commit, closed":     {said: []*model.Comment{back, closed}, want: true},
		"nothing to commit, still open": {said: []*model.Comment{back, closed}, heads: []string{backed}},
	} {
		assert.Equal(t, c.want, model.FixHandedOver(c.said, backed, c.heads, time.Time{}), name)
	}
	later := report(ready, fix)
	later.CreatedAt = time.Time{}.Add(time.Second)
	assert.False(t, model.FixHandedOver([]*model.Comment{back, later}, backed, nil, time.Time{}), "stored too late")
}
