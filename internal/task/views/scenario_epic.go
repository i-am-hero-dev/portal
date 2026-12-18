package views

import (
	"fmt"

	"iamhero.dev/internal/task/model"
)

// stateFailed is the state (and rail) of a scenario that failed or was rejected.
const stateFailed = "failed"

// EpicData is part B of the Scenarios block (HERO-239): the scenarios of a
// task's subtasks added up, one row per subtask that has any.
type EpicData struct {
	// Sum holds the added-up numbers in the shape the summary strip reads.
	// Its score is the average of the subtasks' scores weighted by their
	// scenario counts (each is rounded already, so it can be off by one).
	Sum ScenarioPageData
	// Subtasks is how many subtasks have scenarios.
	Subtasks int
	Rows     []EpicRow
	// Without are the keys of the subtasks that have no scenarios.
	Without []string
}

// EpicRow is one subtask: its scenario states as squares and the number.
type EpicRow struct {
	Key, Title string
	// Rail is the worst scenario: failed, claimed (anything not yet fully
	// shown), shown (all shown) or none (nothing reported on any).
	Rail string
	// Squares are the state of each scenario in order: shown, failed,
	// claimed or none.
	Squares      []string
	Total, Shown int
	Failed       int
	CountLabel   string // "2/3" or "1 fail"
	SquaresLabel string // for screen readers
}

// newEpicData sums the subtasks' scenarios; nil when none has any. It reads
// the subtasks already loaded (one query for the list), so it adds none.
func newEpicData(subtasks []*model.Task) *EpicData {
	e := &EpicData{}
	var scoreSum float64
	var scored int
	for _, st := range subtasks {
		if len(st.Scenarios) == 0 {
			e.Without = append(e.Without, st.Key)
			continue
		}
		row := EpicRow{Key: st.Key, Title: st.Title, Total: len(st.Scenarios)}
		for i := range st.Scenarios {
			sc := &st.Scenarios[i]
			ans := answerOf(st, sc)
			var check *model.ProdCheck
			if sc.Tag == "prod" {
				check = st.ProdCheckOf(sc.ID)
			}
			state, _ := scenarioState(sc, &ans, check, st.CICheckOf(sc.ID), st.VerdictOf(sc.ID))
			row.Squares = append(row.Squares, state)
			switch state {
			case "shown":
				row.Shown++
				e.Sum.Shown++
			case "claimed":
				e.Sum.Claimed++
			case stateFailed:
				row.Failed++
				e.Sum.Failed++
			default:
				e.Sum.NotReported++
			}
		}
		row.Rail = epicRail(&row)
		row.CountLabel = fmt.Sprintf("%d/%d", row.Shown, row.Total)
		if row.Failed > 0 {
			row.CountLabel = fmt.Sprintf("%d fail", row.Failed)
		}
		row.SquaresLabel = fmt.Sprintf("%d of %d shown, %d failed", row.Shown, row.Total, row.Failed)
		if sc := taskScorecard(st); sc != nil {
			scoreSum += float64(sc.Score * row.Total)
			scored += row.Total
		}
		e.Sum.Count += row.Total
		e.Subtasks++
		e.Rows = append(e.Rows, row)
	}
	if e.Subtasks == 0 {
		return nil
	}
	if scored > 0 {
		e.Sum.Score, e.Sum.HasScore = int(scoreSum/float64(e.Sum.Count)+0.5), true
		e.Sum.Ticks = (e.Sum.Score + 5) / 10
	}
	return e
}

// epicRail is the worst scenario of a subtask: red when one failed, green
// only when every one is shown, none when none has any evidence, else amber.
func epicRail(r *EpicRow) string {
	switch {
	case r.Failed > 0:
		return stateFailed
	case r.Shown == r.Total:
		return "shown"
	}
	for _, s := range r.Squares {
		if s != "none" {
			return "claimed"
		}
	}
	return "none"
}

// taskScorecard is the score of one task's scenarios, built the way
// NewScenarioPageData builds it: machine checks replace the agent's answer
// on @prod and @ci scenarios and the owner's verdicts win.
func taskScorecard(t *model.Task) *model.Scorecard {
	return model.ScoreAnswers(t.Scenarios, t.MachineAnswers(t.LastAnswers), t.Verdicts...)
}
