//go:build night

package runnercli

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

const goalMessage = "The goal of this session changed to version"

// goalAgent asks the goal hook for every message, as Claude Code does, writes
// down the answer, and ends its turn after the message about a new goal.
var goalAgent = strings.NewReplacer(
	`      printf '%s\n' "$line" | sed`, `      text=$(printf '%s' "$line" | sed -n 's/.*"content":"\([^"]*\)".*/\1/p')
      [ -n "$text" ] || text=$(printf '%s' "$line" | sed -n 's/.*"text":"\([^"]*\)".*/\1/p')
      say "{\"type\":\"control_request\",\"request_id\":\"ask-$$-$(wc -l < "$AGENT_LOG" | tr -d ' ')\",\"request\":{\"subtype\":\"hook_callback\",\"callback_id\":\"goal\",\"input\":{\"hook_event_name\":\"UserPromptSubmit\",\"prompt\":\"$text\"}}}"
      IFS= read -r answer
      printf 'HOOK %s\n' "$answer" >> "$AGENT_LOG"
      printf '%s\n' "$line" | sed`,
	`*'please finish'*) say`, `*'please finish'*|*'goal of this session changed'*) say '{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"done"}]}}'; say`,
).Replace(listeningAgent)

// deafAgent ends its turns the same way, but never asks for a goal.
var deafAgent = strings.Replace(listeningAgent, `*'please finish'*)`, `*'please finish'*|*'goal of this session changed'*)`, 1)

func (e *sendEnv) tasks() *mongo.Collection { return e.db.Collection("tasks") }

func (e *sendEnv) goal() *proto.SessionGoal {
	g := e.fresh().Goal
	if g == nil {
		return nil
	}
	return &proto.SessionGoal{Version: g.Version, Text: g.Text}
}

// want stores the next version of the goal, as an edit of the task does.
func (e *sendEnv) want(text string) {
	e.t.Helper()
	r := e.fresh()
	g := &model.SessionGoal{Version: 1, Text: text, At: utc.Now()}
	if r.Goal != nil {
		g.Version, g.TurnFor = r.Goal.Version+1, r.Goal.TurnFor
	}
	ok, err := e.runs.SetGoal(context.Background(), r, g.Version-1, g)
	require.NoError(e.t, err)
	require.True(e.t, ok)
}

// startGoalEnv is a session with version 1 of a goal and an open task.
func startGoalEnv(t *testing.T, script string) *sendEnv {
	t.Helper()
	require.NotEqual(t, listeningAgent, script)
	return startSendEnv(t, script, true, func(e *sendEnv) { e.withTask("first goal") })
}

func (e *sendEnv) withTask(goal string) {
	e.t.Helper()
	require.NoError(e.t, e.runs.Set(e.t.Context(), e.rn.TenantID, e.run.ID, bson.D{{Key: "pipeline", Value: model.SessionPipeline}}))
	e.want(goal)
	_, err := e.tasks().InsertOne(e.t.Context(), bson.M{"_id": e.fresh().TaskID, "tenantID": e.rn.TenantID, "status": "in_progress"})
	require.NoError(e.t, err)
}

// handed waits until the runner has given the session this version.
func (e *sendEnv) handed(version int64) {
	e.t.Helper()
	id := e.fresh().SessionID
	require.True(e.t, e.waitForHub(func() bool { return e.pool.goalVersion(e.run.ID.Hex(), id) == version }, 20*time.Second), "goal %d was not handed to the session", version)
}

func (e *sendEnv) goalTurns() []proto.SessionCommand {
	list, _, err := e.cmds.Store.SentCommands(context.Background(), e.fresh())
	require.NoError(e.t, err)
	var out []proto.SessionCommand
	for i := range list {
		if list[i].Kind == proto.CommandGoalTurn {
			out = append(out, list[i])
		}
	}
	return out
}

func (e *sendEnv) ends() *model.Run {
	e.t.Helper()
	require.NoError(e.t, e.cmds.SendOnWeb(e.person(), e.web("please finish")))
	return e.cleaned()
}

// The task changes while the agent works: the agent starts with version 1, is
// not disturbed by 2 and 3, and gets 3 in one more turn when it is done.
func TestGoal_ChangedDuringTheTurn(t *testing.T) {
	t.Parallel()
	e := startGoalEnv(t, goalAgent)
	require.Contains(t, e.log(), "first goal")
	require.True(t, e.waitForHub(func() bool {
		return e.fresh().Hosted.Goal == agent.GoalApplied{Version: 1, Method: agent.GoalBySystemPrompt}
	}, 20*time.Second))

	e.want("second goal")
	e.handed(2)
	e.want("third goal")
	e.handed(3)
	require.Zero(t, e.messages(goalMessage), "no turn while one is running")
	require.True(t, e.fresh().GoalPending())

	r := e.ends()
	require.Equal(t, 1, e.messages(goalMessage+" 3"))
	require.Equal(t, 1, e.messages(goalMessage))
	require.Equal(t, agent.GoalApplied{Version: 3, Method: agent.GoalByGuidance}, r.Hosted.Goal)
	require.EqualValues(t, 3, r.Goal.TurnFor)
	require.False(t, r.GoalPending())
	require.Zero(t, *r.ExitCode)
	require.Contains(t, e.log(), "third goal")
	require.NotContains(t, e.log(), "second goal", "a version in between is skipped")
	require.Len(t, e.goalTurns(), 1)
	require.Equal(t, proto.CommandExecuted, e.goalTurns()[0].State)
	require.Equal(t, 1, strings.Count(e.log(), "START "))
}

func TestGoal_NoTurnWhenNothingChanged(t *testing.T) {
	t.Parallel()
	e := startGoalEnv(t, goalAgent)
	e.ends()
	require.Zero(t, e.messages(goalMessage))
}

// An agent that does not take the goal gets one turn for it, never a second.
func TestGoal_NotTakenIsNotRepeated(t *testing.T) {
	t.Parallel()
	e := startGoalEnv(t, deafAgent)
	e.want("second goal")
	r := e.ends()
	require.Equal(t, 1, e.messages(goalMessage))
	require.True(t, r.GoalPending(), "the run keeps saying that the goal is pending")
}

func TestGoal_NoTurnForAStoppedOrTakenOverSession(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(e *sendEnv){
		"task cancelled": func(e *sendEnv) {
			_, err := e.tasks().UpdateByID(e.t.Context(), e.fresh().TaskID, bson.M{"$set": bson.M{"status": "cancelled"}})
			require.NoError(e.t, err)
		},
		"task given to someone else": func(e *sendEnv) {
			_, err := e.tasks().UpdateByID(e.t.Context(), e.fresh().TaskID, bson.M{"$set": bson.M{"hostedStopAt": utc.Now().Add(time.Second)}})
			require.NoError(e.t, err)
		},
		"take over asked": func(e *sendEnv) {
			require.NoError(e.t, e.runs.Set(e.t.Context(), e.rn.TenantID, e.run.ID, bson.D{{Key: "takeOverAfter", Value: true}}))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := startGoalEnv(t, goalAgent)
			e.want("second goal")
			e.handed(2)
			change(e)
			e.ends()
			require.Zero(t, e.messages(goalMessage))
			require.Empty(t, e.goalTurns())
		})
	}
}

// The runner stops after the hub allowed the turn and before the agent got
// the message. The next runner ends the session instead of letting it wait.
func TestGoal_RunnerStopsBeforeTheTurn(t *testing.T) {
	t.Parallel()
	e := startGoalEnv(t, goalAgent)
	e.want("second goal")
	e.handed(2)
	var lost atomic.Bool
	e.losing(func(q *proto.CommandRequest) bool {
		if q.Op == proto.CommandClose && q.Goal > 0 {
			lost.Store(true)
		}
		return lost.Load()
	})
	require.NoError(t, e.cmds.SendOnWeb(e.person(), e.web("please finish")))
	require.True(t, e.waitForHub(lost.Load, 20*time.Second))
	e.stop()
	require.Equal(t, proto.CommandSending, e.goalTurns()[0].State)
	e.losing(nil)
	e.pool = e.open()
	r := e.cleaned()
	require.Zero(t, e.messages(goalMessage), "a turn nobody can vouch for is not started")
	require.Equal(t, proto.CommandUncertain, e.goalTurns()[0].State)
	require.Zero(t, *r.ExitCode, "the work itself had finished")
}

// The reply that allows the turn is lost once: the session ends, and neither
// waits nor starts a turn that may have been allowed twice.
func TestGoal_AnswerToTheTurnIsLost(t *testing.T) {
	t.Parallel()
	e := startGoalEnv(t, goalAgent)
	e.want("second goal")
	e.handed(2)
	var once atomic.Bool
	e.losing(func(q *proto.CommandRequest) bool {
		return q.Op == proto.CommandClose && q.Goal > 0 && once.CompareAndSwap(false, true)
	})
	r := e.ends()
	require.True(t, once.Load())
	require.Zero(t, e.messages(goalMessage))
	require.True(t, r.GoalPending())
	require.Equal(t, proto.CommandUncertain, e.goalTurns()[0].State)
	require.Zero(t, *r.ExitCode)
}

// The goal changed while the session waited for a person: the agent that a
// retry starts has the newest one from its start.
func TestGoal_RetryStartsWithTheNewest(t *testing.T) {
	t.Parallel()
	e := startGoalEnv(t, goalAgent)
	e.kill()
	require.True(t, e.waitForHub(func() bool { return e.fresh().KeeperIssue == model.KeeperLost }, 30*time.Second))
	e.want("second goal")
	press := e.web("")
	require.NoError(t, e.cmds.RetryOnWeb(e.person(), press))
	e.executed(press.ID)
	require.True(t, e.waitForHub(func() bool {
		return e.fresh().Hosted.Goal == agent.GoalApplied{Version: 2, Method: agent.GoalBySystemPrompt}
	}, 20*time.Second))
	starts := strings.Split(e.log(), "START ")
	require.Len(t, starts, 3)
	require.Contains(t, starts[2], "second goal")
	e.ends()
	require.Zero(t, e.messages(goalMessage))
}
