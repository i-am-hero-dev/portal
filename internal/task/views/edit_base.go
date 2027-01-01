package views

import "iamhero.dev/pkg/formbase"

// EditFields lists what the task edit page can change, as its form shows it.
func EditFields(t *TaskItem) []formbase.Field {
	return []formbase.Field{
		{Name: "title", Value: t.Title},
		{Name: "description", Value: t.Description},
		{Name: "type", Value: orDefault(t.Type, "chore")},
		{Name: "priority", Value: orDefault(t.Priority, "medium")},
	}
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
