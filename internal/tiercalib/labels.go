package tiercalib

import (
	"context"
	"sort"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Labels is the seam for the owner's labelled sample: tasks whose tier the
// owner judged by hand, which is the only way to tell apart tiers that paths
// cannot. The sample itself is built elsewhere; a source of labels only has to
// answer this. A nil Labels, or one with no labels for the project, makes the
// page say there is no sample yet.
type Labels interface {
	// ForProject returns the owner's labels of the project's tasks.
	ForProject(ctx context.Context, projectID bson.ObjectID) ([]Label, error)
}

// labelReport compares the prediction with the owner's labels, for labelled
// tasks that had a prediction (predicted, by task key). It returns nil only
// when there are no labels; with labels but no prediction yet it reports the
// sample size and Labelled 0, so the page can say what is missing.
func labelReport(predicted map[string]string, labels []Label, want *Group) *LabelReport {
	rows := map[string]*LabelRow{}
	if len(labels) == 0 {
		return nil
	}
	rep := &LabelReport{Sample: len(labels)}
	for _, l := range labels {
		p, ok := predicted[l.TaskKey]
		if !ok {
			continue
		}
		row := rows[l.Tier]
		if row == nil {
			row = &LabelRow{Label: l.Tier}
			rows[l.Tier] = row
		}
		rep.Labelled++
		res, dst := "other", &row.Other
		if p == l.Tier {
			rep.Agree++
			res, dst = "agree", &row.Agree
		}
		dst.N++
		if want != nil && *want == (Group{KindLabel, l.Tier, res}) {
			dst.Keys = append(dst.Keys, l.TaskKey)
		}
	}
	for _, row := range rows {
		rep.ByTier = append(rep.ByTier, *row)
	}
	sort.Slice(rep.ByTier, func(i, j int) bool { return rep.ByTier[i].Label < rep.ByTier[j].Label })
	return rep
}
