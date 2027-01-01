package views

import (
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// checkedImages keeps the attachment ids that are real ObjectIDs: they go
// into /attachments/<id> URLs.
func checkedImages(ids []string) []string {
	var out []string
	for _, id := range ids {
		if _, err := bson.ObjectIDFromHex(id); err == nil {
			out = append(out, id)
		}
	}
	return out
}

// buildSheet lays out the selected scenario for the right sheet.
func buildSheet(t *model.Task, sc *model.Scenario, tab string, now time.Time) *ScenarioSheet {
	s := &ScenarioSheet{TaskID: t.ID.Hex(), ID: sc.ID, Name: scenarioName(sc), Tag: sc.Tag, Text: sc.Text, Prod: sc.Tag == "prod",
		Tab: "check", Answer: answerOf(t, sc), Lines: gherkinLines(sc.Text), Author: sc.AuthorName, Question: sc.Question, DuringWork: sc.AddedDuringWork && !accepted(t, sc.ID), Updated: newStamp(sc.UpdatedAt, now)}
	if tab == "history" || tab == "spec" {
		s.Tab = tab
	}
	// EDIT on a card opens the spec tab with the form already open.
	s.EditOpen = tab == "spec"
	var check *model.ProdCheck
	if s.Prod {
		if check = t.ProdCheckOf(sc.ID); check != nil {
			s.Check = buildCheck(check, sc, now)
		}
	}
	if ci := t.CICheckOf(sc.ID); ci != nil {
		sha := ci.SHA
		if len(sha) > 7 {
			sha = sha[:7]
		}
		s.CI = &CIView{Pass: ci.Pass, Name: ci.Name, Conclusion: ci.Conclusion, SHA: sha, URL: CIRunURL(ci), Ran: newStamp(ci.At, now)}
	}
	s.History = buildHistory(t, sc.ID, check, now)
	return s
}

// buildCheck lays the stored check out as request, response and body.
func buildCheck(c *model.ProdCheck, sc *model.Scenario, now time.Time) *CheckView {
	v := &CheckView{Pass: c.Pass, StatusLabel: httpStatusLabel(c.Status), StatusClass: "t-chip t-s-red", URL: c.URL, Ran: newStamp(c.At, now), Reason: c.Reason, Body: parseBody(c.Excerpt), Meta: responseMeta(c), Runs: checkRuns(c)}
	if c.Status >= 100 && c.Status < 400 {
		v.StatusClass = "t-chip t-s-green"
	}
	if spec, ok := model.ParseProdSpec(sc.Text); ok {
		if spec.Status != 0 {
			v.Expect = "status " + itoa(spec.Status)
		}
		if spec.Body != "" {
			if v.Expect != "" {
				v.Expect += " · "
			}
			v.Expect += `body contains "` + spec.Body + `"`
		}
	}
	return v
}

// buildHistory merges the scenario's logged changes with its machine check
// into one stream, newest first.
func buildHistory(t *model.Task, id string, check *model.ProdCheck, now time.Time) []HistoryRow {
	type item struct {
		at  time.Time
		row HistoryRow
	}
	var items []item
	for i := range t.ScenarioHistory {
		h := &t.ScenarioHistory[i]
		if h.ID != id {
			continue
		}
		row := HistoryRow{At: newStamp(h.At, now), Kind: h.Action, By: h.By, ByID: h.ByID, Agent: agentAuthor(h.By)}
		switch h.Action {
		case model.ScenarioEdited:
			row.Before, row.After = h.Before, h.After
		case model.ScenarioAcceptedLog, model.ScenarioRejectedLog:
			row.Note = h.After // the owner's note
		}
		items = append(items, item{h.At, row})
	}
	if check != nil {
		items = append(items, item{check.At, HistoryRow{At: newStamp(check.At, now), Kind: "machine", Pass: check.Pass, Note: httpStatusLabel(check.Status)}})
	}
	slices.SortStableFunc(items, func(a, b item) int { return b.at.Compare(a.at) })
	rows := make([]HistoryRow, len(items))
	for i := range items {
		rows[i] = items[i].row
	}
	return rows
}
