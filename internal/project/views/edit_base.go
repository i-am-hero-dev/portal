package views

import (
	"strconv"

	"iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/formbase"
)

// EditFields lists what the edit form can change, as the form shows it.
func EditFields(p *model.Project) []formbase.Field {
	return []formbase.Field{
		{Name: "name", Value: p.Name},
		{Name: "description", Value: p.Description},
		{Name: "overview", Value: p.Overview},
		{Name: "type", Value: p.EffectiveType()},
		{Name: "status", Value: p.EffectiveStatus()},
		{Name: "area", Value: p.Area},
		{Name: "reviewEveryDays", Value: reviewEvery(p)},
	}
}

func editBases(p *model.Project) []formbase.Field {
	if p == nil {
		return nil
	}
	return formbase.Bases(EditFields(p))
}

func reviewEvery(p *model.Project) string {
	if p.ReviewEveryDays <= 0 {
		return strconv.Itoa(model.DefaultReviewEveryDays)
	}
	return strconv.Itoa(p.ReviewEveryDays)
}

// cardTriggers refreshes the project's card when its name, status or texts change.
func cardTriggers(p *model.Project) string {
	return "fresh-refresh, project-changed-" + p.ID.Hex() + " from:body, project-changed from:body, poll-offline-5m from:body"
}
