package model

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	headA, headB = strings.Repeat("a", 40), strings.Repeat("b", 40)
	gateAt       = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
)

func gateRecord() *Delivery {
	return &Delivery{PRs: []PR{{Repo: "acme/app", Number: 7, State: PROpen, HeadSHA: headA}}}
}

func gateOf(sha, state string, at time.Time) *MergeGate {
	return &MergeGate{SHA: sha, At: at, Checks: []GateCheck{{Name: GateScenarios, State: state}}}
}

func TestSetGate_OfAnEarlierHead(t *testing.T) {
	d := gateRecord()
	kept, _ := d.SetGate("acme/app", 7, gateOf(headB, GateHolds, gateAt))
	assert.False(t, kept)
	kept, _ = d.SetGate("acme/app", 8, gateOf(headA, GateHolds, gateAt))
	assert.False(t, kept, "a pull request that is not recorded")
	d.PRs[0].State = "closed"
	kept, _ = d.SetGate("acme/app", 7, gateOf(headA, GateHolds, gateAt))
	assert.False(t, kept)
	assert.Nil(t, d.PRs[0].GateNow())
}

func TestSetGate_AnOlderLook(t *testing.T) {
	d := gateRecord()
	kept, news := d.SetGate("Acme/App", 7, gateOf(headA, GatePassed, gateAt))
	assert.True(t, kept && news)
	kept, _ = d.SetGate("acme/app", 7, gateOf(headA, GateHolds, gateAt.Add(-time.Second)))
	assert.False(t, kept)
	assert.Equal(t, GatePassed, d.PRs[0].GateNow().Checks[0].State)
	kept, news = d.SetGate("acme/app", 7, gateOf(headA, GatePassed, gateAt.Add(time.Second)))
	assert.True(t, kept)
	assert.False(t, news, "a page shows the same")
}

func TestSetGate_BackToAnEarlierHead(t *testing.T) {
	d := gateRecord()
	d.SetGate("acme/app", 7, gateOf(headA, GateHolds, gateAt))
	push := func(sha string) {
		require.True(t, d.SetPR(&PR{Repo: "acme/app", Number: 7, State: PROpen, HeadSHA: sha, At: d.PRs[0].At.Add(time.Minute)}))
	}
	push(headB)
	assert.Nil(t, d.PRs[0].GateNow())
	push(headA)
	assert.Nil(t, d.PRs[0].GateNow(), "A is judged anew")
}

func TestPull_KeepsTheGateOfTheSameHead(t *testing.T) {
	d := gateRecord()
	d.SetGate("acme/app", 7, gateOf(headA, GateHolds, gateAt))
	d.SetPR(&PR{Repo: "acme/app", Number: 7, State: PROpen, HeadSHA: headA, Title: "a new title", At: gateAt})
	assert.NotNil(t, d.PRs[0].GateNow())
	d.SetPR(&PR{Repo: "acme/app", Number: 7, State: "closed", HeadSHA: headA, At: gateAt.Add(time.Minute)})
	assert.Nil(t, d.PRs[0].GateNow())
}
