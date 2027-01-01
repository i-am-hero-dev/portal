package endcause_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/task/endcause"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestOf(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { x := now.Add(d); return &x }
	msg := func(change func(*agentmsg.Message)) *agentmsg.Message {
		m := &agentmsg.Message{CreatedAt: now.Add(-2 * time.Minute)}
		if change != nil {
			change(m)
		}
		return m
	}
	old := msg(func(m *agentmsg.Message) { m.CreatedAt = now.Add(-agentmsg.DirectTTL) })
	step := bson.NewObjectID()
	work, text := taskmodel.AssignmentEnd{}, taskmodel.AssignmentEnd{Settle: &step}
	leased := func(m *agentmsg.Message) { m.LeaseUntil = at(time.Minute) }
	recalled := func(m *agentmsg.Message) { m.RecalledAt = at(-time.Minute) }
	for name, c := range map[string]struct {
		end   taskmodel.AssignmentEnd
		msg   *agentmsg.Message
		ended bool
		want  string
		until *time.Time
	}{
		"removed by a recall":      {end: taskmodel.AssignmentEnd{Recalled: true}, want: endcause.Recalled},
		"seen":                     {end: work, msg: msg(func(m *agentmsg.Message) { m.SeenAt, m.DeliveredAt = at(0), at(0) }), ended: true, want: endcause.Seen},
		"seen on the assignment":   {end: taskmodel.AssignmentEnd{SeenAt: at(0)}, want: endcause.Seen},
		"uncertain":                {end: work, msg: msg(func(m *agentmsg.Message) { m.UncertainAt = at(0) }), ended: true, want: endcause.Uncertain},
		"delivered":                {end: work, msg: msg(func(m *agentmsg.Message) { m.DeliveredAt = at(0) }), ended: true, want: endcause.Delivered},
		"queued":                   {end: work, msg: msg(nil), want: endcause.Pending, until: at(agentmsg.DirectTTL - 2*time.Minute)},
		"held past its hour":       {end: work, msg: msg(func(m *agentmsg.Message) { m.CreatedAt, m.LeaseUntil = now.Add(-2*time.Hour), at(time.Minute) }), want: endcause.Pending, until: at(time.Minute)},
		"recalled while held":      {end: work, msg: msg(func(m *agentmsg.Message) { leased(m); recalled(m) }), want: endcause.Pending, until: at(time.Minute)},
		"recalled, lease over":     {end: work, msg: msg(recalled), want: endcause.Recalled},
		"recalled and old":         {end: work, msg: msg(func(m *agentmsg.Message) { m.CreatedAt = now.Add(-2 * time.Hour); recalled(m) }), want: endcause.Recalled},
		"text step, queued":        {end: text, msg: msg(nil), want: endcause.Suppressed},
		"text step, taken back":    {end: text, msg: msg(recalled), want: endcause.Suppressed},
		"text step, held":          {end: text, msg: msg(leased), want: endcause.Pending, until: at(time.Minute)},
		"text step, never queued":  {end: text, ended: true, want: endcause.Suppressed},
		"hour over, open":          {end: work, msg: old, want: endcause.NeverDelivered},
		"hour over, ended":         {end: work, msg: old, ended: true, want: endcause.SessionEnded},
		"never queued, open":       {end: work, want: endcause.NeverDelivered},
		"never queued, ended":      {end: work, ended: true, want: endcause.SessionEnded},
		"lease over without write": {end: work, msg: msg(func(m *agentmsg.Message) { m.CreatedAt, m.LeaseUntil = now.Add(-2*time.Hour), at(0) }), want: endcause.NeverDelivered},
	} {
		cause, until := endcause.Of(&c.end, c.msg, c.ended, now)
		assert.Equal(t, c.want, cause, name)
		if c.until == nil {
			assert.True(t, until.IsZero(), name)
		} else {
			assert.True(t, c.until.Equal(until), name)
		}
	}
}
