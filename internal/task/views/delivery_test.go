package views

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func recWith(f func(d *deliverymodel.Delivery)) *deliverymodel.Delivery {
	d := &deliverymodel.Delivery{TaskKey: "HERO-1"}
	f(d)
	return d
}

func TestNewDeliveryView_Stages(t *testing.T) {
	deployed := recWith(func(d *deliverymodel.Delivery) {
		d.SetDeploy(deliverymodel.Deploy{Env: deliverymodel.EnvProduction, SHA: "a", At: utc.Now().Add(-3 * time.Hour)}, nil)
	})
	cases := []struct {
		name, status, label, class string
		rec                        *deliverymodel.Delivery
		warn                       bool
		nilView                    bool
	}{
		{name: "no record", status: "todo", rec: nil, nilView: true},
		{name: "empty record", status: "todo", rec: &deliverymodel.Delivery{}, nilView: true},
		{name: "branch", status: "in_progress", label: "branch", class: "t-s-out", rec: recWith(func(d *deliverymodel.Delivery) {
			d.SetBranch(deliverymodel.Branch{Repo: "o/r", Name: "f/HERO-1"})
		})},
		{name: "open PR", status: "review", label: "PR #7", class: "t-c-blue", rec: recWith(func(d *deliverymodel.Delivery) {
			d.SetPR(&deliverymodel.PR{Repo: "o/r", Number: 7, State: deliverymodel.PROpen})
		})},
		{name: "merged, task done: warn", status: taskmodel.StatusDone, label: "merged", class: "t-c-violet", warn: true, rec: recWith(func(d *deliverymodel.Delivery) {
			d.SetPR(&deliverymodel.PR{Repo: "o/r", Number: 7, State: deliverymodel.PRMerged})
		})},
		{name: "deployed, task done: no warning", status: taskmodel.StatusDone, label: "prod", class: "t-s-green", rec: deployed},
		{name: "staging only, task done: still warns", status: taskmodel.StatusDone, label: "staging", class: "t-c-blue", warn: true, rec: recWith(func(d *deliverymodel.Delivery) {
			d.SetDeploy(deliverymodel.Deploy{Env: "staging", SHA: "a", At: utc.Now()}, nil)
		})},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := NewDeliveryView(c.rec, c.status)
			if c.nilView {
				assert.Nil(t, v)
				return
			}
			assert.Equal(t, c.label, v.Label)
			assert.Equal(t, c.class, v.Class)
			assert.Equal(t, c.warn, v.Warn)
		})
	}
	v := NewDeliveryView(deployed, "done")
	assert.Equal(t, "3 hours ago", v.When)
	assert.Equal(t, "prod", v.ChipText())
	w := NewDeliveryView(recWith(func(d *deliverymodel.Delivery) { d.SetBranch(deliverymodel.Branch{Name: "b"}) }), "done")
	assert.Equal(t, "done · not live", w.ChipText())
	assert.Equal(t, "t-s-amber", w.ChipClass())
}

// A second pull request is open next to a merged one: the row names it, and the
// task page links it first, also when older ones fill the line.
func TestNewDeliveryView_OpenPRNextToMergedWork(t *testing.T) {
	d := recWith(func(d *deliverymodel.Delivery) {
		for n := 1; n <= 4; n++ {
			d.SetPR(&deliverymodel.PR{Repo: "o/r", Number: n, State: deliverymodel.PRMerged, URL: "https://github.com/o/r/pull/1"})
		}
		d.SetPR(&deliverymodel.PR{Repo: "o/r", Number: 5, State: deliverymodel.PROpen, URL: "https://github.com/o/r/pull/5"})
	})
	v := NewDeliveryView(d, "in_progress")
	assert.Equal(t, "merged", v.Label)
	assert.Equal(t, "merged · PR #5 open", v.ChipText())
	assert.Equal(t, "delivery: merged, pull request #5 is open", v.Tooltip())
	assert.Len(t, v.PRs, maxDeliveryPRs)
	assert.Equal(t, 5, v.PRs[0].Number)
	assert.Contains(t, renderSource(t, DeliveryFragment(sourceTaskID, v)), "#5</b> open")
	assert.Equal(t, "done · not live", NewDeliveryView(d, taskmodel.StatusDone).ChipText())
}

// Agents write branch names, PR titles and URLs: none may become live markup.
func TestDeliveryFragment_EscapesUntrustedText(t *testing.T) {
	d := recWith(func(d *deliverymodel.Delivery) {
		d.SetBranch(deliverymodel.Branch{Name: "<img src=x onerror=alert(1)>"})
		d.SetPR(&deliverymodel.PR{Repo: "o/r", Number: 1, State: deliverymodel.PROpen, Title: "<script>alert(1)</script>", URL: "javascript:alert(1)"})
		d.SetPR(&deliverymodel.PR{Repo: "o/r", Number: 2, State: deliverymodel.PROpen, Title: "ok", URL: "https://github.com/o/r/pull/2"})
	})
	v := NewDeliveryView(d, "todo")
	out := renderSource(t, DeliveryFragment(sourceTaskID, v))
	assert.NotContains(t, out, "<img")
	assert.NotContains(t, out, "<script")
	assert.NotContains(t, out, "javascript:")
	assert.Contains(t, out, `href="https://github.com/o/r/pull/2"`)
	assert.Contains(t, out, `rel="noopener noreferrer"`)
	assert.Contains(t, out, `hx-boost="false"`)
	badge := renderSource(t, DeliveryBadge(v))
	assert.Contains(t, badge, "PR #1")
}

// Without a record the line shows nothing, but the wrapper stays with its
// push listener, so the line can appear later without a reload.
func TestDeliveryFragment_NilKeepsWrapper(t *testing.T) {
	out := renderSource(t, DeliveryFragment(sourceTaskID, nil))
	assert.Contains(t, out, `id="task-delivery"`)
	assert.Contains(t, out, "task-panel-delivery-"+sourceTaskID+" from:body")
	assert.NotContains(t, out, "delivery</span>", "no label without a record")
	assert.NotContains(t, out, "t-kv")
}
