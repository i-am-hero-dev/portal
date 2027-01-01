package model_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
)

// payers is the tasks that pay for an answer at that second after now.
func payers(ivs []model.Interval, sec float64) []string {
	var out []string
	for _, iv := range model.PaidOnce(ivs) {
		if iv.Covers(now.Add(time.Duration(sec * float64(time.Second)))) {
			out = append(out, iv.TaskKey)
		}
	}
	return out
}

// claim is a claim interval of session s between these seconds after now; to < 0 = open.
func claim(key string, from, to int) model.Interval {
	iv := model.Interval{ID: bson.NewObjectID(), SessionID: "s", TaskKey: key, From: now.Add(time.Duration(from) * time.Second)}
	if to >= 0 {
		end := now.Add(time.Duration(to) * time.Second)
		iv.To = &end
	}
	return iv
}

func TestPaidOnce_ASwitchGivesEachAnswerToOneClaim(t *testing.T) {
	ivs := []model.Interval{claim("A", 0, 60), claim("B", 60, -1)}
	for sec, want := range map[float64]string{54.999: "A", 55: "B", 59: "B", 60: "B", 61: "B"} {
		assert.Equal(t, []string{want}, payers(ivs, sec), sec)
	}
}

// Claims closer together than the slack: the answer that called the first stays with it.
func TestPaidOnce_QuickSwitches(t *testing.T) {
	ivs := []model.Interval{claim("A", 10, 12), claim("B", 12, 13), claim("C", 13, -1)}
	for sec, want := range map[float64]string{5: "A", 9.999: "A", 10: "B", 11.999: "B", 12: "C", 20: "C"} {
		assert.Equal(t, []string{want}, payers(ivs, sec), sec)
	}
}

// Claims that share no moment, and those of other sessions, stay as they are.
func TestPaidOnce_ClaimsApartStay(t *testing.T) {
	other := claim("C", 60, -1)
	other.SessionID = "t"
	ivs := []model.Interval{claim("A", 0, 60), claim("B", 66, -1), other}
	assert.ElementsMatch(t, []string{"A", "C"}, payers(ivs, 59))
	assert.Equal(t, []string{"C"}, payers(ivs, 60.5))
}

// A release reopens B a moment later than now, and C is claimed before that: B ends
// before its From.
func TestPaidOnce_AClaimRightAfterARelease(t *testing.T) {
	released := now.Add(60 * time.Second)
	a, b, c := claim("A", 0, 60), claim("B", 0, 62), claim("C", 62, -1)
	b.From = model.StartAfter(released)
	for _, ivs := range [][]model.Interval{{a, b, c}, {c, b, a}} {
		for sec, want := range map[float64]string{56: "A", 58: "A", 60: "A", 60.5: "C", 61: "C", 62: "C", 63: "C"} {
			assert.Equal(t, []string{want}, payers(ivs, sec), sec)
		}
	}
}
