package service

import (
	"errors"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
)

// The wake and each guide retry a silent decision round the same way: once more, an open
// session after the counted ends or without hosting, cancelled and limit ends not counted.
func TestDecisionRetry_TheGuidesAgreeWithTheWake(t *testing.T) {
	silent := &runnermodel.Run{State: runnermodel.RunFailed}
	cancelled := &runnermodel.Run{State: runnermodel.RunCancelled}
	limited := &runnermodel.Run{State: runnermodel.RunExited, Limit: &runnermodel.LimitWait{}}
	for name, c := range map[string]struct {
		runs  []*runnermodel.Run
		spent bool
	}{
		"no counted end":              {[]*runnermodel.Run{cancelled, limited}, false},
		"one counted end":             {[]*runnermodel.Run{cancelled, silent, limited, cancelled}, false},
		"two counted ends among them": {[]*runnermodel.Run{silent, cancelled, limited, silent}, true},
	} {
		n := 0
		for _, r := range c.runs {
			if r.CountsAsSilent() {
				n++
			}
		}
		assert.Equal(t, c.spent, n >= runnermodel.MaxNoVerdict, name)
	}

	again := unanswered(&model.Event{TaskKey: "DEMO-2"})
	assert.Contains(t, again, "Start it again")
	assert.Contains(t, again, "when that is refused because no computer hosts it", "no hosting")
	assert.Contains(t, unanswered(&model.Event{TaskKey: "DEMO-2", Spent: true}), "No other hosted round starts")

	after := "After " + strconv.Itoa(runnermodel.MaxNoVerdict) + " (cancels and limits not counted), with no hosted Codex"
	guides := map[string][]string{
		"rules": {"A round without an answer: start one more.", after},
		"../../../.claude/skills/orchestrate/SKILL.md": {"it starts it again", "after " + strconv.Itoa(runnermodel.MaxNoVerdict) + " such rounds, or when none can be hosted",
			"A cancelled round or one that a usage limit ended is not one of the " + strconv.Itoa(runnermodel.MaxNoVerdict)},
		"../../../docs/dod/orchestrator/the-orchestrator-follows-the-rules-of-the-hand-run-one.md": {"says to start the round again",
			"after " + strconv.Itoa(runnermodel.MaxNoVerdict) + " such rounds, or when none can be hosted", "a cancelled round or one that a usage limit ended is not counted"},
	}
	for path, wants := range guides {
		text := []byte(rules)
		if path != "rules" {
			var err error
			text, err = os.ReadFile(path)
			if errors.Is(err, fs.ErrNotExist) {
				continue // not part of this tree
			}
			require.NoError(t, err)
		}
		flat := strings.Join(strings.Fields(string(text)), " ")
		for _, want := range wants {
			assert.Contains(t, flat, want, path)
		}
	}
}
