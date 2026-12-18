package feedback

// PageData feeds the feedback page.
type PageData struct {
	Items []*Item
	// Developer: the viewer is on the developer allowlist — sees every
	// account's reports and gets the reply form.
	Developer bool
}

// openCount counts reports that still need work.
func openCount(items []*Item) int {
	n := 0
	for _, it := range items {
		if !it.Closed() {
			n++
		}
	}
	return n
}

// kindClass colours the kind chip.
func kindClass(kind string) string {
	switch kind {
	case KindBug:
		return "t-s-red"
	case KindMissing:
		return "t-s-amber"
	case KindConfusing:
		return "t-c-violet"
	default:
		return "t-c-teal"
	}
}

// statusClass colours the status chip.
func statusClass(st string) string {
	switch st {
	case StatusFixed:
		return "t-s-green"
	case StatusWontFix:
		return "t-c-gray"
	case StatusNeedInfo:
		return "t-s-amber"
	default:
		return "t-s-out"
	}
}

// statuses is the order of the developer's status select.
var statuses = []string{StatusOpen, StatusFixed, StatusNeedInfo, StatusWontFix}

// resultRole: a refusal is announced as an alert, a success as a status.
func resultRole(ok bool) string {
	if ok {
		return "status"
	}
	return "alert"
}

// liveTrigger refreshes the feedback list when the server says a report
// was sent, got screenshots or a reply (HERO-320), on the freshness dot,
// and by a slow poll while the push stream is down. It waits while a
// developer is typing a reply (window.iamBusy, static/js/app.js), so a
// push cannot drop the text.
const liveTrigger = "feedback-changed from:body, fresh-refresh, poll-offline-5m from:body"

// liveSkip holds the push while a reply is being typed (see skipWhile in
// internal/task/views/push.go for the format).
const liveSkip = "feedback-changed|busy|#feedback-list"
